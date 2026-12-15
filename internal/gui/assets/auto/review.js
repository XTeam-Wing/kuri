import { canInspect, collect, groupHTML, kinds, n, rank, reviewLabels, total } from './groups.js';
import { kuriScene } from './scene.js';
import { previewForced } from '../cleanup/force.js';
import { $, closeDialog, feedback, modal, render, show, toast } from '../core/dom.js';
import { esc, size } from '../core/format.js';
import { ico } from '../core/icons.js';
import { rowsByID, switchPage } from '../core/session.js';
import { uniqueBytes } from '../core/targets.js';
import { settings } from '../pages/providers.js';
import { detail } from '../scan/detail.js';

const max = 1000,
  chunk = 40;

const root = () => document.getElementById('autoPage');
const checked = new Set(),
  expanded = new Set();
let plan = {},
  groups = [],
  all = [],
  tab = 'all',
  filter = '',
  shown = chunk,
  ready = false,
  locked = false;

const selectedRows = () => all.filter(r => checked.has(r.id) && rank(r) !== 'hold');
// Whole directories are an explicit selection, separate from the
// ordinary select-all action. In the manual tab users can batch-select them.

const bulkRows = () =>
  groups
    .flatMap(g => g.items)
    .filter(r => rank(r) !== 'hold' && (rank(r) !== 'manual' || tab === 'manual' || tab === 'picked'));

function mount() {
  root().innerHTML = `
  ${kuriScene.template()}
  <div class="au-stage-body">
  <section id="scanActivity" aria-label="实时扫描数据" hidden></section>
  <section class="au-panel">
   <div class="au-tools"><div id="auTabs"></div><label class="search">${ico('search')}<input type="search" id="auSearch" autocomplete="off" placeholder="搜索项目或路径" aria-label="搜索项目或路径"></label></div>
   <div id="auShortcuts" hidden></div>
   <div id="auRows"></div>
  </section>
  </div>
  <div class="au-foot" id="auFoot"></div>`;
  $('auSearch').oninput = e => {
    filter = e.target.value.trim().toLowerCase();
    shown = chunk;
    paintList(true);
    paintTools();
  };
  root().addEventListener('click', onClick);
  root().addEventListener('change', onChange);
}

const action = (name, text, icon = '', style = 'mini', disabled = false) =>
  '<button class="' +
  style +
  '" data-au="' +
  name +
  '" ' +
  (disabled ? 'disabled' : '') +
  '>' +
  (icon ? ico(icon) : '') +
  text +
  '</button>';

function paintHead() {
  const picks = selectedRows();
  kuriScene.paint(plan, {
    ready,
    locked,
    action,
    selected: picks.length,
    bytes: uniqueBytes(picks),
    manual: all.filter(r => rank(r) === 'maybe' && !checked.has(r.id)).length,
    ai: all.filter(r => r.ai && r.provider && r.provider !== 'rules').length
  });
}

function paintTools() {
  root().querySelector('.au-tools').hidden = !ready || !all.length;
  if (!ready || !all.length) {
    $('auShortcuts').hidden = true;
    return;
  }
  const counts = { all: all.length, yes: 0, maybe: 0, manual: 0, hold: 0, picked: checked.size };
  for (const r of all) counts[rank(r)]++;
  render(
    'auTabs',
    Object.keys(reviewLabels)
      .filter(k => ready || k !== 'picked')
      .map(
        k =>
          '<button data-filter="' +
          k +
          '" aria-pressed="' +
          (tab === k) +
          '">' +
          reviewLabels[k] +
          ' <span>' +
          n(counts[k]) +
          '</span></button>'
      )
      .join('')
  );
  const manual = selectedRows().filter(r => rank(r) === 'maybe').length;
  const forced = selectedRows().filter(r => rank(r) === 'manual').length;
  paintShortcuts();
  const notice = '<span class="au-warning">' + ico('info') + '确认后永久删除</span>';
  const available = bulkRows();
  const full = available.length > 0 && available.every(r => checked.has(r.id));
  const pick =
    action(
      'all',
      (full
        ? '取消全选'
        : tab === 'manual'
          ? '全选手动项'
          : tab === 'all' && counts.manual
            ? '全选常规项'
            : '全选可清理项') +
        ' · ' +
        n(available.length),
      '',
      'link au-select-all',
      !available.length || locked
    ) +
    (counts.yes ? action('recommend', '仅选推荐', '', 'link', locked) : '') +
    action('clear', '清空选择', '', 'link', !checked.size || locked);
  const selected =
    '<span class="au-sel">已选 <b>' +
    n(checked.size) +
    '</b> 项' +
    (forced ? ' · 含 ' + n(forced) + ' 项强删' : manual ? ' · 含 ' + n(manual) + ' 项需复核' : '') +
    '</span>';

  render(
    'auFoot',
    pick +
      notice +
      '<span class="spacer"></span>' +
      selected +
      '<span class="au-gain">' +
      size(uniqueBytes(selectedRows())) +
      '</span>' +
      action(
        'confirm',
        forced ? '核对并删除' : '一键清理',
        forced ? 'trash' : 'wand',
        forced ? 'gold with-force' : 'gold',
        !checked.size || !plan.version || (plan.expired && forced !== checked.size) || locked
      )
  );
}
// Only the server's individually reviewed worktree files qualify. Never
// infer eligibility from a suffix, a folder prefix or a model response.

function oldFiles(category) {
  const before = Date.now() / 1000 - 7 * 86400;
  return groups
    .flatMap(g => g.items)
    .filter(r => {
      if (r.kind !== 'artifact' || rank(r) !== 'maybe' || !(r.modified > 0 && r.modified <= before)) return false;
      const local = r.path.split('/.local/').at(-1);
      if (
        /(?:^|[./_ -])(?:logs?|ndjson|jsonl|reports?|junit|test[-_ ]?(?:reports?|results?)|coverage)(?:[./_ -]|$)|日志|测试(?:报告|记录|结果)/i.test(
          local
        )
      )
        return false;
      return category === 'downloads' ? ['下载包', '下载分片'].includes(r.tag) : r.tag === '压缩包';
    });
}

function paintShortcuts() {
  const buttons = [];
  if (ready && (tab === 'all' || tab === 'maybe')) {
    for (const [key, title] of [
      ['downloads', '旧下载'],
      ['archives', '旧压缩包']
    ]) {
      const files = oldFiles(key);
      if (!files.length) continue;
      const on = files.every(r => checked.has(r.id));
      buttons.push(
        '<button data-quick="' +
          key +
          '" aria-pressed="' +
          on +
          '" ' +
          (locked ? 'disabled' : '') +
          '>' +
          (on ? '取消' : '选择') +
          title +
          ' <span>' +
          n(files.length) +
          ' 项 · ' +
          size(total(files)) +
          '</span></button>'
      );
    }
  }
  $('auShortcuts').hidden = !buttons.length;
  render(
    'auShortcuts',
    buttons.length
      ? '<span title="仅选当前筛选结果中至少七天未修改的工作树下载包、分片或压缩包，含折叠组。">当前筛选 · ≥ 7 天未修改 · 独占</span>' +
          buttons.join('') +
          '<button data-au="paths" ' +
          (!checked.size ? 'disabled' : '') +
          '>查看已选路径' +
          ico('next') +
          '</button>'
      : ''
  );
}

function paintList(reset = false) {
  const problems = (plan.failed || []).map(message => '<li>' + esc(message) + '</li>').join('');
  const failures = problems
    ? '<details class="au-fail" open><summary>未完成的项目 · ' +
      n(plan.failed.length) +
      '</summary><ul>' +
      problems +
      '</ul></details>'
    : '';
  // Filter before grouping. Selecting a search result must never select
  // hidden siblings from the same checkout or batch of temporary files.
  groups = collect(
    all.filter(
      r =>
        (tab === 'all' || (tab === 'picked' ? checked.has(r.id) : rank(r) === tab)) &&
        (!filter || [r.owner, r.name, r.path, r.purpose, r.reason].join(' ').toLowerCase().includes(filter))
    )
  );
  let body = groups
    .slice(0, shown)
    .map(g => groupHTML(g, { checked, expanded, ready, locked }))
    .join('');
  if (groups.length > shown)
    body += action('more', '再显示 ' + Math.min(chunk, groups.length - shown) + ' 组', '', 'mini au-next');
  if (!body && !problems) {
    const moving = plan.phase === 'moving',
      done = plan.phase === 'done',
      error = plan.phase === 'error';
    const filtered = all.length > 0;
    const title = moving
      ? '正在逐项核对文件'
      : done
        ? '清理结束'
        : error
          ? '本次操作已暂停'
          : filtered
            ? '没有匹配项'
            : '没有需要审核的项目';
    const note = moving
      ? '已删除 ' + n(plan.moved) + ' 项。停止后，尚未处理的项目会保留。'
      : done
        ? '部分应用会在下次启动时重新生成缓存。'
        : error
          ? plan.executionError
            ? '请在清理记录里核对已完成的操作。'
            : '尚未删除文件。可以重新分析，或查看已有扫描明细。'
          : filtered
            ? '试试其他关键词，或清除筛选条件。'
            : '可以前往空间地图，按目录查看磁盘用量。';
    const next =
      done || plan.executionError
        ? action('log', '查看清理记录', 'clock')
        : moving
          ? ''
          : error
            ? action('home', '查看扫描明细', 'disk')
            : filtered
              ? action('clear-filter', '清除筛选', 'refresh')
              : action('open-map', '打开空间地图', 'map');
    body =
      '<div class="k-empty"><div class="k-seal">' +
      (moving ? ico('refresh') : done ? ico('check') : error ? ico('info') : filtered ? ico('search') : kuriScene.acorn) +
      '</div>' +
      '<strong>' +
      title +
      '</strong><p>' +
      note +
      '</p>' +
      next +
      '</div>';
  }
  const log = problems ? action('log', '查看清理记录', 'clock', 'mini k-log') : '';
  render('auRows', failures + body + log);
  for (const checkbox of $('auRows').querySelectorAll('[data-partial]')) checkbox.indeterminate = true;
  if (reset) $('auRows').scrollTop = 0;
}

function paint(reset = false) {
  paintHead();
  if (plan.phase === 'scanning' || plan.phase === 'analyzing') return;
  paintList(reset);
  paintTools();
}

function choose(items, on) {
  if (!ready || locked) return;
  let capped = false;
  for (const r of items) {
    if (rank(r) === 'hold') continue;
    if (!on) checked.delete(r.id);
    else if (checked.size < max) checked.add(r.id);
    else if (!checked.has(r.id)) capped = true;
  }
  if (capped) {
    $('auRows').__html = null;
    toast('每次最多选择 ' + n(max) + ' 项。已保留前 ' + n(max) + ' 项，请核对选择。');
  }
  paint();
}

function onChange(e) {
  const el = e.target;
  if (!el.matches('.au-tick')) return;
  const g = groups[Number(el.dataset.groupIndex)],
    i = Number(el.dataset.entry);
  if (!g) return;
  choose(i < 0 ? g.items : [g.items[i]], el.checked);
}

function confirmSelection() {
  if (!ready || locked || !plan.version) return;
  const picks = selectedRows(),
    ids = picks.map(r => r.id),
    version = plan.version;
  if (!ids.length || ids.length > max) return;
  const forced = picks.filter(r => rank(r) === 'manual');
  if (forced.length) {
    const regular = picks.filter(r => rank(r) !== 'manual');
    if (regular.length && plan.expired) return toast('常规清单已过期，请重新分析。');
    return previewForced(
      forced.map(r => rowsByID.get(r.itemID)),
      regular,
      version
    );
  }
  if (plan.expired) return;
  const manual = picks.filter(r => rank(r) === 'maybe');
  const scope = ['cache', 'artifact', 'temp']
    .map(k => {
      const count = picks.filter(r => r.kind === k).length;
      return count ? kinds[k] + ' ' + n(count) + ' 项' : '';
    })
    .filter(Boolean)
    .join(' · ');
  const list = picks
    .map(
      r =>
        '<div class="au-proof"><span><bdi>' +
        esc(r.name) +
        '</bdi>' +
        (rank(r) === 'maybe' ? ' <em>需复核</em>' : '') +
        '<bdi class="au-path">' +
        esc(r.path) +
        '</bdi>' +
        '<small>' +
        esc(r.impact || r.reason || r.purpose || '请核对用途与备份。') +
        '</small></span><b>' +
        size(r.private) +
        '</b></div>'
    )
    .join('');
  show(
    '永久删除前，请核对清单',
    '<div id="auConfirm">' +
      '<div class="au-danger-note"><strong>永久删除，不经过废纸篓，无法恢复</strong>' +
      '<div>将删除下列所有已选项目，包括其他筛选下的选择。选中的目录包含其全部内容。</div></div>' +
      '<div class="summary"><div><span>已选项目</span><b>' +
      n(ids.length) +
      ' 项</b></div><div><span>目录及文件占用</span><b>' +
      size(total(picks, 'size')) +
      '</b></div><div><span>合计独占</span><b>' +
      size(total(picks)) +
      '</b></div></div>' +
      '<strong>' +
      scope +
      '</strong>' +
      (manual.length
        ? '<p class="confirmtext">含 ' +
          n(manual.length) +
          ' 项主动勾选的复核项，可能包含唯一的日志、压缩包或测试结果。请确认已另行备份。</p>'
        : '') +
      '<p>删除前会核对文件身份与内容变化。已打开的文件可能需等程序关闭后才释放空间。</p>' +
      list +
      '</div>',
    [
      ['返回审核', closeDialog],
      [
        '永久删除 ' + n(ids.length) + ' 项',
        async () => {
          if (
            locked ||
            !ready ||
            plan.expired ||
            plan.version !== version ||
            ids.length !== checked.size ||
            ids.some(id => !checked.has(id))
          )
            return feedback('清单已变化，请返回重新核对。');
          closeDialog();
          await act(() => controls.execute(ids));
        },
        'mini au-delete',
        'trash'
      ]
    ]
  );
  modal.classList.add('wide');
  const foot = $('modalFoot');
  foot.firstElementChild.focus({ preventScroll: true });
  foot.lastElementChild.onkeydown = event => {
    if (event.key === 'Enter') event.preventDefault();
  };
}

async function act(handler) {
  if (locked) return;
  locked = true;
  paint();
  try {
    await handler();
  } catch (error) {
    feedback(error.message || '未能完成操作，请重新分析。');
  } finally {
    locked = false;
    paint();
  }
}

function onClick(e) {
  const button = e.target.closest('button');
  if (!button || button.disabled) return;
  if (button.dataset.au === 'explain-scan')
    return show('分析说明', '<p>' + esc(plan.message) + '</p>', [['知道了', closeDialog, 'gold']]);
  if (button.dataset.au === 'open-map') return switchPage('map');
  if (button.dataset.quick) {
    const files = oldFiles(button.dataset.quick);
    return choose(files, !files.every(r => checked.has(r.id)));
  }
  if (button.dataset.forceIndex !== undefined) {
    const g = groups[Number(button.dataset.forceIndex)];
    if (!canInspect(g, ready, locked) || g.bucket !== 'manual') return toast('项目已更新，请重新核对。');
    return previewForced([rowsByID.get(g.items[0].itemID)]);
  }
  if (button.dataset.inspectIndex !== undefined) {
    const g = groups[Number(button.dataset.inspectIndex)];
    if (canInspect(g, ready, locked)) detail(g.items[0].itemID, null, g.items[0]);
    else toast('项目已更新，请重新分析。');
    return;
  }
  if (button.dataset.filter) {
    tab = button.dataset.filter;
    shown = chunk;
    paintList(true);
    paintTools();
    kuriScene.reveal($('auRows'));
    return;
  }
  if (button.dataset.expand !== undefined) {
    const g = groups[Number(button.dataset.expand)];
    if (!g) return;
    if (expanded.has(g.key)) expanded.delete(g.key);
    else expanded.add(g.key);
    paintList();
    return;
  }
  switch (button.dataset.au) {
    case 'home':
      return switchPage('home');
    case 'clear-filter':
      tab = 'all';
      filter = '';
      $('auSearch').value = '';
      shown = chunk;
      paint(true);
      return;
    case 'all': {
      const available = bulkRows();
      return choose(available, !available.every(r => checked.has(r.id)));
    }
    case 'recommend':
      checked.clear();
      return choose(
        all.filter(r => rank(r) === 'yes'),
        true
      );
    case 'clear':
      return choose(all, false);
    case 'paths':
      tab = 'picked';
      filter = '';
      $('auSearch').value = '';
      shown = chunk;
      paintList(true);
      for (const g of groups) if (g.items.length > 1) expanded.add(g.key);
      paintTools();
      paintList(true);
      return;
    case 'more':
      shown += chunk;
      return paintList();
    case 'confirm':
      return confirmSelection();
    case 'refresh':
      return act(() => controls.refresh());
    case 'stop':
      return act(() => controls.stop());
    case 'settings':
      return settings();
    case 'log':
      return switchPage('log');
  }
}
let controls;

function update(state, actions) {
  controls = actions;
  if (!state || !root()) return;
  if (!$('auRows')) mount();
  const fresh = plan.version !== state.version || (!ready && state.phase === 'ready');
  plan = state;
  ready = plan.phase === 'ready';
  all = Array.isArray(plan.rows) ? plan.rows : [];
  if (fresh) {
    checked.clear();
    expanded.clear();
    filter = '';
    tab = 'all';
    shown = chunk;
    $('auSearch').value = '';
    if (ready) for (const r of all) if (rank(r) === 'yes' && checked.size < max) checked.add(r.id);
  } else {
    const ids = new Set(all.filter(r => rank(r) !== 'hold').map(r => r.id));
    for (const id of checked) if (!ids.has(id)) checked.delete(id);
    if (!ready) tab = 'all';
  }
  paint(fresh);
}
const kuriAuto = { render: update };

export { kuriAuto };
