import { api } from '../core/api.js';
import { $, closeDialog, feedback, modal, setText, show, toast } from '../core/dom.js';
import { esc, size } from '../core/format.js';
import { operation, refresh, selected, setOperation, state, switchPage } from '../core/session.js';
import { canForce, uniqueBytes } from '../core/targets.js';

async function previewForced(items, regular = [], ticket = '') {
  if (operation || state.busy || state.scanning || !items.length) return;
  if (!items.every(canForce)) return toast('扫描结果已变化，请重新分析。');
  if (items.length > 512) return toast('每次最多核对 512 个手动项目，请按路径筛选后再试。');
  const ids = items.map(i => i.id);
  const payload = regular.length ? { ids, autoIDs: regular.map(r => r.id), confirm: ticket } : { ids };
  const ctl = new AbortController();
  const cancel = () => {
    ctl.abort();
    closeDialog();
  };
  show(
    '正在核对所选目标',
    '<p>核对目录和工作树身份，确认前不会删除任何内容。</p><progress class="forceProgress"></progress>',
    [['取消', cancel]]
  );
  const marker = $('modalBody').firstElementChild;
  let data;
  try {
    data = await api('/api/force/plan', payload, ctl.signal);
  } catch (e) {
    if (marker.isConnected && modal.open && !ctl.signal.aborted) feedback(e.message);
    return;
  }
  if (!marker.isConnected || !modal.open) return;
  const list = data.items || [],
    ordinary = data.autoItems || [],
    count = list.length + ordinary.length;
  const pickedIDs = new Set(regular.map(r => r.id));
  if (list.some(i => !ids.includes(i.id)) || ordinary.some(r => !pickedIDs.has(r.id)))
    return feedback('清单已变化，请重新选择。');
  const skipped = (data.skipped || []).map(reason => '<p>' + esc(reason) + '</p>').join('');
  if (!list.length || !data.ticket) return show('没有可执行的目标', skipped || '请重新扫描。', [['关闭', closeDialog]]);
  const trees = list.filter(it => it.group === 'worktree'),
    volumes = list.filter(it => it.group === 'docker');
  const body = list
    .map(it => {
      const tree = it.group === 'worktree',
        volume = it.group === 'docker';
      const origin = volume ? '容器卷 · 引擎内数据' : it.path;
      const risk = tree
        ? (it.branch
            ? '分支 ' +
              it.branch +
              ' · 扫描时有 ' +
              (it.changed || 0) +
              ' 项改动、' +
              (it.untracked || 0) +
              ' 项未跟踪文件。'
            : '') +
          (it.ignored ? '包含 ' + it.ignored + ' 个 Git 忽略项。' : '') +
          (it.branch === '分离 HEAD' ? '未被分支引用的提交可能丢失。' : '') +
          '整个目录及未提交、未跟踪和忽略文件都会删除。' +
          (it.active || '')
        : volume
          ? '此卷中的持久数据将丢失。不会移除引用它的容器。'
          : it.impact || it.reason || '删除此目录及全部内容。';
      return (
        '<div class="forceRow"><div><strong>' +
        esc(it.name) +
        '</strong><bdi>' +
        esc(origin) +
        '</bdi><p>' +
        esc(risk) +
        '</p></div><b>' +
        size(volume ? it.size : it.private) +
        '</b></div>'
      );
    })
    .join('');
  const extra = ordinary.length
    ? '<details class="forceSkipped"><summary>同时清理 ' +
      ordinary.length +
      ' 个常规项目 · ' +
      size(uniqueBytes(ordinary)) +
      ' · 查看路径</summary>' +
      ordinary
        .map(
          r =>
            '<div class="forceRow"><div><strong>' +
            esc(r.name) +
            '</strong><bdi>' +
            esc(r.path) +
            '</bdi><p>' +
            esc(r.impact || r.reason) +
            '</p></div><b>' +
            size(r.private) +
            '</b></div>'
        )
        .join('') +
      '</details>'
    : '';
  const scope =
    (trees.length ? '含 ' + trees.length + ' 个工作树目录。已登记的附加工作树会从 Git 注销，主仓库和分支保留。' : '') +
    (volumes.length ? '含 ' + volumes.length + ' 个容器卷，卷用量单独统计。' : '');
  show(
    '确认强制删除 ' + count + ' 项？',
    '<div class="au-danger-note"><strong>永久删除，无法恢复</strong><div>包括所有已选目录中的文件，不经过废纸篓。' +
      scope +
      '</div></div>' +
      '<p class="forceIntro">合计独占 ' +
      size(uniqueBytes([...list, ...ordinary])) +
      ' · 仅处理本次确认单列出的项目。打开的文件可能延迟释放空间。</p>' +
      (skipped ? '<details open class="forceSkipped"><summary>以下项目不单独执行</summary>' + skipped + '</details>' : '') +
      body +
      extra,
    [
      ['返回', closeDialog],
      ['强制删除 ' + count + ' 项', () => executeForced(data), 'mini au-delete', 'trash']
    ]
  );
  modal.classList.add('wide');
  $('modalFoot').firstElementChild.focus({ preventScroll: true });
  $('modalFoot').lastElementChild.onkeydown = e => {
    if (e.key === 'Enter') e.preventDefault();
  };
}

async function executeForced(data) {
  if (operation || state.busy || state.scanning) return;
  const ids = data.items.map(i => i.id),
    autoIDs = (data.autoItems || []).map(r => r.id),
    count = ids.length + autoIDs.length,
    confirm = data.ticket;
  setOperation(true);
  $('closeModal').disabled = true;
  show(
    '正在强制删除',
    '<progress class="forceProgress" max="' + count + '" value="0"></progress><p id="forceDetail">正在比对文件变化…</p>',
    [
      [
        '停止后续操作',
        async () => {
          await api('/api/auto/stop', { confirm });
          $('modalFoot').firstElementChild.disabled = true;
        }
      ]
    ]
  );
  const bar = $('modalBody').querySelector('progress');
  let timer;
  async function status() {
    if (!bar.isConnected) return;
    try {
      const s = await api('/api/auto/status', { confirm });
      if (!bar.isConnected) return;
      bar.value = s.checked;
      setText($('forceDetail'), '已核对 ' + s.checked + ' / ' + count + ' 项，已永久删除 ' + s.moved + ' 项。');
    } catch {}
    if (bar.isConnected) timer = setTimeout(status, 600);
  }
  timer = setTimeout(status, 350);
  try {
    const result = await api('/api/force/delete', { ids, autoIDs, confirm, name: 'force-permanent' });
    for (const id of ids) selected.delete(id);
    show(
      '已永久删除 ' + result.moved + ' 项',
      '<p>已完成的操作无法恢复。</p>' + result.failed.map(x => '<p class="confirmtext">' + esc(x) + '</p>').join(''),
      [
        [
          '清理记录',
          () => {
            closeDialog();
            switchPage('log');
          }
        ],
        ['完成', closeDialog, 'gold']
      ]
    );
  } catch (e) {
    show('操作未完成', '<p>' + esc(e.message) + ' 请核对清理记录。</p>', [['关闭', closeDialog]]);
  } finally {
    clearTimeout(timer);
    setOperation(false);
    $('closeModal').disabled = false;
    await refresh();
  }
}

export { previewForced };
