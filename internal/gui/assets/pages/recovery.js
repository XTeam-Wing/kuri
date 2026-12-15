import { api } from '../core/api.js';
import { $, closeDialog, render, setText, show, toast } from '../core/dom.js';
import { dateTime, esc, size, sum } from '../core/format.js';
import { appIcon, ico } from '../core/icons.js';
import { page, refresh, short, state, switchPage } from '../core/session.js';

// Keep this report local and fetch it only while the user views the history.
// Restore stays on the existing confirmation flow in app.js.

const labels = {
  permanent: '已永久删除',
  present: '仍在废纸篓',
  restored: '已恢复',
  missing: '原条目已不在',
  changed: '同名项已变化',
  unknown: '未能核对'
};

const count = n => n.toLocaleString('zh-CN');
const icons = {
  开发依赖: 'package',
  工作树: 'git',
  工作树产物: 'archive',
  临时文件: 'folder',
  缓存与索引: 'cache',
  模型: 'package',
  安装与更新: 'disk',
  日志: 'terminal'
};
let rows = [],
  revision = 0,
  checking = false,
  ready = false,
  locked = false;

function mount() {
  if ($('recoveryList')) return;
  $('history').innerHTML = `
   <div id="recoveryMetrics" role="status">正在核对清理记录…</div>
   <div class="recoveryFilters">
    <select id="recoveryFilter" aria-label="记录状态">
      <option value="">全部状态</option><option value="present">仍在废纸篓</option>
      <option value="permanent">已永久删除</option><option value="restored">已恢复</option><option value="other">不在或无法核对</option>
    </select>
    <select id="recoveryType" aria-label="项目类型"><option value="">全部类型</option></select>
    <label class="search">${ico('search')}<input type="search" id="recoveryQuery" placeholder="搜索名称或原路径" aria-label="搜索清理记录"></label>
    <span class="spacer"></span>
    <select id="recoverySort" aria-label="记录排序"><option value="size">独占最大</option><option value="time">最近处理</option></select>
    <button class="mini" id="recoveryCheck">${ico('refresh')}重新核对</button>
   </div>
   <div id="recoveryTotals"></div>
   <div id="recoveryList"></div>`;
  for (const id of ['recoveryFilter', 'recoveryType', 'recoverySort']) $(id).onchange = drawList;
  $('recoveryQuery').oninput = drawList;
  $('recoveryCheck').onclick = () => check(true);
  $('recoveryList').onclick = async e => {
    const btn = e.target.closest('[data-recovery]');
    if (!btn || btn.disabled) return;
    btn.disabled = true;
    try {
      await api('/api/reveal', { id: btn.dataset.recovery, confirm: 'recovery' });
    } catch (err) {
      toast(err.message);
      check(true);
    } finally {
      btn.disabled = false;
    }
  };
}

function showReport(report, history) {
  const byID = new Map((report.entries || []).map(entry => [entry.id, entry]));
  rows = history.map(record => {
    const entry = byID.get(record.id);
    return {
      ...record,
      category: entry?.category || '其他记录',
      status: record.permanent ? 'permanent' : record.restored ? 'restored' : entry?.status || 'unknown'
    };
  });
  const select = $('recoveryType'),
    selected = select.value;
  const types = [...new Set(rows.map(row => row.category))];
  render('recoveryType', '<option value="">全部类型</option>' + types.map(t => '<option>' + esc(t) + '</option>').join(''));
  select.value = types.includes(selected) ? selected : '';
  const summary = (label, value) => '<div><span>' + label + '</span><strong>' + value + '</strong></div>';
  const unavailable = report.other == null && !report.present;
  render(
    'recoveryMetrics',
    '<div class="recoveryOverview">' +
      summary('仍在废纸篓 · 移入时独占', unavailable ? '待核对' : size(report.private)) +
      summary('已核实的栗子项目', unavailable ? '—' : count(report.present) + ' 项') +
      summary('其他废纸篓项目', report.other == null ? '—' : count(report.other) + ' 项') +
      summary('已恢复', count(rows.filter(r => r.status === 'restored').length) + ' 项') +
      '</div>' +
      (report.warning ? '<p class="recoveryWarning">' + esc(report.warning) + '</p>' : '') +
      '<p>移入废纸篓后仍占用磁盘。上方只统计匹配记录的历史独占量，实际可释放空间可能变化。其他项目仅计数，栗子不会清空废纸篓。</p>'
  );
  drawList();
}

function drawList() {
  const status = $('recoveryFilter').value,
    type = $('recoveryType').value;
  const query = $('recoveryQuery').value.trim().toLowerCase();
  const selected = rows.filter(
    row =>
      (!status ||
        (status === 'other' ? !['present', 'restored', 'permanent'].includes(row.status) : status === row.status)) &&
      (!type || row.category === type) &&
      (!query || [row.path, row.name, row.category, short(row.path)].some(v => v.toLowerCase().includes(query)))
  );
  const present = selected.filter(row => row.status === 'present');
  locked = !!(state.busy || state.scanning);
  selected.sort(
    $('recoverySort').value === 'time'
      ? (a, b) => b.when - a.when
      : (a, b) => Number(b.status === 'present') - Number(a.status === 'present') || b.private - a.private || b.when - a.when
  );
  setText(
    $('recoveryTotals'),
    count(selected.length) +
      ' 条记录' +
      (present.length ? '　·　已核实 ' + count(present.length) + ' 项　·　移入时独占 ' + size(sum(present, 'private')) : '')
  );
  const empty = rows.length
    ? '<div class="emptymsg">没有匹配的清理记录</div>'
    : '<div class="emptymsg"><img src="icon.png" alt=""><strong>还没有清理记录</strong><p>首次清理后，可在这里核对记录。</p><button class="link" id="homeLink">查看智能推荐</button></div>';
  render(
    'recoveryList',
    selected
      .map(row => {
        const found = row.status === 'present';
        const hint = found ? 'review' : row.status === 'restored' ? 'low' : 'keep';
        const action = found
          ? '<button class="mini" data-recovery="' +
            esc(row.id) +
            '" aria-label="在访达中查看 ' +
            esc(row.name) +
            '">' +
            ico('folder') +
            '访达</button>' +
            '<button class="mini" data-restore="' +
            esc(row.id) +
            '" ' +
            (locked ? 'disabled' : '') +
            '>恢复</button>'
          : '';
        return (
          '<div class="historyrow">' +
          appIcon(icons[row.category] || 'archive') +
          '<div title="' +
          esc(row.path) +
          '"><b><bdi>' +
          esc(row.name) +
          '</bdi></b><small><bdi>' +
          esc(short(row.path)) +
          '</bdi></small></div>' +
          '<div class="recoveryMeta">' +
          esc(row.category) +
          '<time>' +
          dateTime(row.when) +
          '</time></div>' +
          '<div class="recoveryBytes">' +
          size(row.private) +
          '<small>' +
          (row.permanent ? '删除时独占' : '移入时独占') +
          '</small></div>' +
          '<span class="badge ' +
          hint +
          '">' +
          esc(labels[row.status] || labels.unknown) +
          '</span>' +
          '<span class="recoveryActions">' +
          action +
          '</span></div>'
        );
      })
      .join('') || empty
  );
}

function invalidate() {
  revision++;
  ready = checking = false;
  rows = [];
  if (!$('recoveryList')) return;
  render('recoveryMetrics', '正在核对清理记录…');
  render('recoveryList', '');
  setText($('recoveryTotals'), '');
}

async function check(force = false) {
  if (page !== 'log') return;
  mount();
  if (checking) return;
  if (ready && !force) {
    // Reuse the rendered report, including the user's filters and position.
    if (locked === !!(state.busy || state.scanning)) return;
    locked = !locked;
    for (const button of $('recoveryList').querySelectorAll('[data-restore]')) {
      button.disabled = locked;
    }
    return;
  }
  checking = true;
  const version = revision;
  $('recoveryCheck').disabled = true;
  const snapshot = state.history || [];
  let report;
  try {
    report = await api('/api/recovery');
  } catch (error) {
    report = { entries: [], other: null, warning: error.message || '暂时无法核对废纸篓，请稍后重试。' };
  }
  if (version !== revision) return;
  checking = false;
  $('recoveryCheck').disabled = false;
  showReport(report, snapshot);
  ready = true;
}
const kuriRecovery = { render: () => check(), invalidate };

function bindRecovery() {
  $('history').onclick = e => {
    if (e.target.id === 'homeLink') return switchPage('home');
    const id = e.target.dataset.restore;
    if (!id) return;
    const record = state.history.find(entry => entry.id === id);
    show(
      '恢复到原位置？',
      '<p>若同名文件夹已被重新创建，栗子将停止恢复。</p><div class="path">' + esc(record.path) + '</div>',
      [
        ['取消', closeDialog],
        [
          '恢复',
          async () => {
            await api('/api/restore', { id });
            closeDialog();
            toast('已恢复，正在刷新扫描');
            await api('/api/scan', {});
            refresh();
          },
          'gold'
        ]
      ]
    );
  };
}

export { bindRecovery, kuriRecovery };
