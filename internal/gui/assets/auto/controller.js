import { kuriAuto } from './review.js';
import { api } from '../core/api.js';
import { toast } from '../core/dom.js';
import { operation, page, refresh, selected, setOperation, state, switchPage } from '../core/session.js';
import { kuriOrganize } from '../pages/organize.js';
import { providers } from '../pages/providers.js';

// An active window may schedule analysis. Only the review confirmation
// handler can reach execute(), which uses the server's one-use ticket.

let current = { phase: 'scanning', version: '', rows: [], message: '正在读取本机磁盘与项目记录…' };
let epoch = 0,
  controller,
  expires = 0,
  seen = '',
  automatic = false,
  stopped = false;
let expiresTimer,
  progressTimer,
  started = Date.now(),
  tempGroups = [];

function draw(next) {
  current = { ...next, started, tempGroups };
  if (page === 'auto') kuriAuto.render(current, controls);
}

const update = changes => draw({ ...current, ...changes });

function interrupt() {
  clearTimeout(expiresTimer);
  controller?.abort();
  controller = null;
  epoch++;
}

function invalidate() {
  if (current.phase === 'moving') return;
  interrupt();
  seen = '';
  expires = 0;
  stopped = false;
  started = Date.now();
  tempGroups = [];
  scanning('正在更新审核清单…');
}

function enter() {
  if (current.phase === 'ready' && !current.expired && Date.now() >= expires) expired();
  kuriAuto.render(current, controls);
  if (state) observe(state);
}

function expired() {
  if (current.phase !== 'ready') return;
  interrupt();
  update({ expired: true, background: false, message: '当前显示上次清单。执行许可已过期，请重新分析后再清理。' });
}

function ready(message, background = false) {
  if (Date.now() >= expires) return update({ phase: 'error', message: '清单已过期，请重新分析。', rows: [] });
  update({ phase: 'ready', message, background });
  clearTimeout(expiresTimer);
  expiresTimer = setTimeout(expired, expires - Date.now() + 100);
}

const scanning = (message, stage = 'scan') => draw({ phase: 'scanning', stage, version: '', rows: [], message });

function observe(s) {
  if (!s || stopped || current.phase === 'moving' || current.phase === 'done') return;
  if (s.scanning) {
    if (seen) invalidate();
    if (s.started > 0) started = s.started * 1000;
    const count = (s.scanItems || s.items || []).length;
    scanning(count ? '已发现 ' + count + ' 项，正在检查应用缓存和开发目录' : '正在检查应用缓存、工作树和容器资源');
    return;
  }
  if (s.busy || s.analyzing) return;
  const stamp = s.started + '-' + s.finished;
  if (stamp === seen) return;
  seen = stamp;
  if (!s.finished) return update({ phase: 'error', message: s.error || '没有完整扫描记录，请重新分析。' });
  prepare(s.error || '');
}

async function prepare(scanWarning) {
  interrupt();
  const job = epoch;
  controller = new AbortController();
  const { signal } = controller;
  const safe = () => job === epoch && !signal.aborted;
  const payload = automatic && providers.payload();
  let notice = scanWarning;
  try {
    scanning('正在核对临时文件的来源和所属项目', 'organize');
    for (;;) {
      const data = await kuriOrganize.read();
      if (!safe()) return;
      if (!data.scanning) {
        tempGroups = (data.groups || []).filter(g => g.area === 'temp');
        break;
      }
      await new Promise(resolve => setTimeout(resolve, 900));
      if (!safe()) return;
    }
    scanning('正在核对独占空间、文件身份和工作树产物', 'verify');
    const plan = await api('/api/auto/plan', {}, signal);
    if (!safe()) return;
    if (!plan.ticket || !Array.isArray(plan.rows)) throw Error('清单不完整，请重新分析。');
    expires = plan.expires * 1000;
    notice += plan.warning || '';
    const rows = plan.rows;
    if (payload) for (const row of rows) row.selected = false;
    const mode = payload ? providers.label(payload.provider) : '基础规则';
    const priority = plan.priority ?? plan.total;
    draw({
      phase: 'analyzing',
      version: plan.ticket,
      rows,
      total: priority,
      completed: 0,
      message: payload ? '正在使用 ' + mode + ' 评估去标识的用途、活动和重建成本。' : '正在整理审核清单…'
    });
    if (!payload) return ready('基础规则已推荐 ' + rows.filter(r => r.selected).length + ' 项。' + notice);
    if (priority === 0 && plan.total) ready('暂无自动预选项。可全选可清理项，AI 正在补充用途。', true);
    const byID = new Map(rows.map(r => [r.id, r]));
    let completed = 0,
      warning = '';
    while (completed < plan.total) {
      const batch = await api('/api/auto/assess', { confirm: plan.ticket, ...payload }, signal);
      if (!safe()) return;
      if (batch.completed <= completed || batch.total !== plan.total) throw Error('评估进度已过期，请重新分析。');
      for (const change of batch.updates) {
        const row = byID.get(change.id);
        if (!row) continue;
        row.ai = change.ai;
        row.provider = change.provider;
        row.reason = change.reason;
        row.selected = row.kind !== 'protected' && change.selected;
      }
      completed = batch.completed;
      warning = batch.warning || warning;
      if (completed < priority)
        update({ completed, message: mode + ' 正在评估优先清理范围 ' + completed + ' / ' + priority + ' 组…' });
      else if (completed < plan.total)
        ready(
          '已推荐 ' +
            rows.filter(r => r.selected).length +
            ' 项，现可清理。AI 正在补充说明 ' +
            completed +
            ' / ' +
            plan.total +
            ' 组。' +
            warning,
          true
        );
    }
    ready((warning || 'AI 分析完成，推荐 ' + rows.filter(r => r.selected).length + ' 项。') + notice);
  } catch (error) {
    if (!safe()) return;
    if (current.phase === 'analyzing' || current.phase === 'ready') ready(error.message + ' 未完成评估的项目不预选。');
    else update({ phase: 'error', message: error.message, rows: [] });
  } finally {
    if (job === epoch) controller = null;
  }
}

async function restart() {
  if (current.phase === 'moving' || operation || state?.busy) return;
  invalidate();
  scanning('正在重新扫描…');
  try {
    if (!state?.scanning) await api('/api/scan', {});
    await refresh();
  } catch (error) {
    update({ phase: 'error', message: error.message });
  }
}

function selectMode(enable) {
  if (current.phase === 'moving') return;
  automatic = !!enable;
  invalidate();
  scanning('正在准备审核清单…');
  if (enable) switchPage('auto');
  observe(state);
}

async function stop() {
  if (current.phase === 'moving') {
    await api('/api/auto/stop', { confirm: current.version });
    if (current.phase === 'moving') update({ message: '已请求停止，正在完成当前项。' });
    return;
  }
  interrupt();
  stopped = true;
  if (current.phase === 'analyzing' || current.phase === 'ready') return ready('已停止 AI 分析。未完成评估的项目未预选。');
  if (current.phase === 'scanning') {
    update({ phase: 'error', message: '本次整理已停止，没有删除文件。' });
    if (state?.scanning) {
      await api('/api/stop', {});
      refresh();
    }
  }
}

async function execute(ids) {
  if (current.phase !== 'ready' || !ids.length || operation || state.busy || state.scanning) return;
  if (Date.now() >= expires) return expired();
  interrupt();
  const ticket = current.version;
  setOperation(true);
  started = Date.now();
  draw({
    phase: 'moving',
    version: ticket,
    rows: [],
    completed: 0,
    total: ids.length,
    moved: 0,
    message: '逐项核对目标，跳过已变化或无法核实的内容。'
  });
  async function progress() {
    if (current.phase !== 'moving') return;
    try {
      const status = await api('/api/auto/status', { confirm: ticket });
      if (current.phase === 'moving') update({ completed: status.checked, moved: status.moved });
    } catch {}
    if (current.phase === 'moving') progressTimer = setTimeout(progress, 700);
  }
  progressTimer = setTimeout(progress, 350);
  try {
    const result = await api('/api/auto/delete', { confirm: ticket, ids, name: 'permanent' });
    const msg = '已永久删除 ' + result.moved + ' 项。' + (result.failed.length ? '有未完成的项目，请核对下方原因。' : '');
    draw({ phase: 'done', version: ticket, rows: [], ...result, message: msg });
    if (page !== 'auto') toast(msg);
  } catch (error) {
    update({ phase: 'error', executionError: true, message: error.message + ' 可在清理记录中核对是否已有项目完成。' });
  } finally {
    clearTimeout(progressTimer);
    setOperation(false);
    selected.clear();
    refresh();
  }
}
// Keep button callbacks private to this controller and its renderer.
const controls = {
  execute(ids) {
    void execute(ids);
  },
  refresh() {
    void restart();
  },
  stop
};
const autoBoard = { observe, enter, invalidate, selectMode };

export { autoBoard };
