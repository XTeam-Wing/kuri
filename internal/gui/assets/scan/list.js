import { $, render, setText } from '../core/dom.js';
import { dateTime, esc, size, sum, when } from '../core/format.js';
import { appIcon, ico } from '../core/icons.js';
import { operation, picked, rowsByID, selected, short, state } from '../core/session.js';
import {
  activityNote,
  canForce,
  canMove,
  fromCodex,
  hasArtifacts,
  ignoredTree,
  labels,
  lineFor,
  localUse,
  manualItem,
  readyTree,
  uniqueBytes,
  validAI
} from '../core/targets.js';
import { aiLabel, analysisStatus, badge, treeName } from './summary.js';

const groups = { all: '智能推荐', cache: '应用缓存', ai: 'AI 工具', worktree: '工作树', deps: '项目依赖', docker: 'Docker' };
let group = 'all';
let codexOnly = false,
  treeFilter = 'all';

const trees = () => state.items.filter(item => item.group === 'worktree' && item.branch);

function gauge() {
  const used = state.capacity ? 1 - state.free / state.capacity : 0;
  $('free').textContent = size(state.free);
  $('total').textContent = size(state.capacity);
  $('percent').textContent = Math.round(100 * used) + '%';
  const parts = [];
  for (let index = 0; index < 58; index++) {
    const progress = index / 57;
    const angle = ((180 + 180 * progress) * Math.PI) / 180;
    const active = progress < used;
    const move = radius => [(112 + Math.cos(angle) * radius).toFixed(2), (112 + Math.sin(angle) * radius).toFixed(2)];
    const color = active
      ? 'hsl(' + (258 + progress * 138) + ' ' + (74 + progress * 22) + '% ' + (74 - progress * 7) + '%)'
      : '#41434f';
    parts.push(
      '<path d="M' + move(84) + ' L' + move(105) + '" stroke="' + color + '" stroke-linecap="round" stroke-width="3.25"/>'
    );
  }
  render('gauge', parts.join(''));
}

function low() {
  return state.items.filter(item => item.profile === 'safe' && canMove(item) && item.private > 0);
}

function deep() {
  return state.items.filter(item => ['safe', 'deep'].includes(item.profile) && canMove(item) && item.private > 0);
}

function selection() {
  const list = picked(),
    safe = low(),
    wide = deep();
  $('picked').textContent = list.length;
  $('gains').textContent = size(uniqueBytes(list));
  $('clear').classList.toggle('on', !!list.length);
  $('clear').disabled = !list.length;
  $('clear').title = '清空选择';
  $('clear').setAttribute('aria-label', '清空选择');
  const manual = list.some(i => !canMove(i));
  $('force').hidden = !list.length;
  $('force').disabled = !list.length || operation || state.scanning || state.busy;
  $('clean').hidden = manual;
  $('plan').disabled = !list.length;
  $('clean').disabled = !list.length || state.scanning || operation || state.busy;
  $('clean').title = state.scanning ? '扫描结束后可复核清理' : '逐项确认后移至废纸篓';
  $('choose').disabled = !safe.length || operation || state.scanning;
  $('deep').disabled = !wide.length || operation || state.scanning;
  $('deep').querySelector('span').textContent = '预览深度方案' + (wide.length && !state.scanning ? ' · ' + wide.length : '');
  $('choose').querySelector('span').textContent =
    '稳妥方案' + (safe.length && !state.scanning ? ' · ' + size(sum(safe, 'private')) : '');
  $('choose').title = '只预览近期未修改的低风险缓存';
  $('deep').title = '预览可重建缓存和闲置项目依赖';
  setText($('analysis'), state.analyzing ? '正在总结…' : '清理建议');
}

function matchesSearch(item) {
  const q = $('query').value.trim().toLowerCase();
  return (
    !q ||
    [item.name, item.path, item.branch, item.reason, item.origin, item.purpose, item.ai, item.context?.subject]
      .join(' ')
      .toLowerCase()
      .includes(q)
  );
}

function paint() {
  gauge();
  const treeMode = group === 'worktree';
  const whole = treeMode && treeFilter === 'ready';
  $('homePage').classList.toggle('treeView', treeMode);
  $('ordinaryProfiles').hidden = treeMode;
  $('treeProfiles').hidden = $('treeFoot').hidden = !treeMode;
  setText(
    $('metricTitle'),
    whole ? '可核对整树 · 独占空间' : treeMode ? '工作树内可核对的产物 · 独占空间' : '深度清理预计可释放'
  );
  setText($('targetHeading'), treeMode ? '工作树与用途' : '清理目标与用途');
  setText($('riskHeading'), treeMode ? '整树状态' : '清理建议');
  setText($('amountHeading'), whole ? '整树独占' : treeMode ? '产物独占' : '独占空间');
  setText($('actionHeading'), treeMode ? '单独操作' : '单项操作');
  const gain = $('sort').querySelector('[value="gain"]');
  setText(gain, whole ? '独占最大' : treeMode ? '产物最大' : '释放最多');
  setText($('sortText'), $('sort').selectedOptions[0].textContent);
  const usable = deep();
  const scope = treeMode ? trees().filter(it => (!codexOnly || fromCodex(it)) && matchesSearch(it)) : [];
  const files = scope.filter(hasArtifacts),
    ready = scope.filter(readyTree);
  const amount = size(whole ? sum(ready, 'private') : treeMode ? sum(files, 'artifactBytes') : sum(usable, 'private')).split(
    ' '
  );
  render('reclaim', state.scanning ? '扫描中<small> …</small>' : amount[0] + ' <small>' + amount[1] + '</small>');
  const reviewed = usable.filter(validAI).length;
  const treeHint = whole
    ? ready.length + ' 棵工作树　·　逐棵确认，保留分支'
    : sum(files, 'artifactCount') + ' 个候选文件　·　未计入深度方案';
  const individual = state.items.filter(manualItem).length;
  const locked = state.items.filter(item => item.profile === 'blocked' && !manualItem(item)).length;
  const regularHint = [
    analysisStatus() || (reviewed ? 'AI 已总结 ' + reviewed + ' 项' : '本机评估完成'),
    individual ? individual + ' 项可手动移除' : '',
    locked + ' 项建议保留'
  ]
    .filter(Boolean)
    .join('　·　');
  setText($('sub'), state.scanning ? '正在检查磁盘占用与 Git 状态' : state.error || (treeMode ? treeHint : regularHint));
  if (treeMode) {
    for (const [id, type, label, count] of [
      ['filterArtifacts', 'artifacts', '可整理产物', files.length],
      ['filterReady', 'ready', '可核对整树', ready.length]
    ]) {
      const button = $(id);
      setText(button.querySelector('span'), label + ' · ' + count + ' 棵');
      button.setAttribute('aria-pressed', treeFilter === type);
      button.disabled = !count && treeFilter !== type;
    }
  }
  $('line').hidden = !state.scanning;
  $('scan').querySelector('span').textContent = state.scanning ? '停止扫描' : '重新扫描';
  $('scan').classList.toggle('spin', state.scanning);
  $('scan').disabled = operation || state.busy;
  $('scan').title = state.scanning
    ? '停止当前扫描'
    : (state.finished ? '上次完成于 ' + dateTime(state.finished) + '。' : '') + '按住 Option 点击以全量扫描';
  selection();
  table();
}

function priority(item) {
  if (group === 'worktree') {
    if (hasArtifacts(item)) return 1e4 + Math.log2(1 + (item.artifactBytes || 0));
    if (readyTree(item)) return 1e3 + Math.log2(1 + item.private);
  }
  if (manualItem(item)) return Math.log2(1 + item.private / 1e6) * 4.5;
  if (item.active || item.risk === 'keep') return -1e3 + Math.log2(1 + item.size);
  const actual = item.group === 'docker' ? item.size : item.private;
  const weight = Math.log2(1 + actual / 1e6);
  const bonus = canMove(item) ? 12 : 0;
  return (
    item.score * 0.42 +
    weight * 4.5 +
    bonus +
    (item.risk === 'low' ? 9 : 0) -
    (item.group === 'deps' && item.private < 20e6 ? 35 : 0)
  );
}
// Keep existing row and checkbox nodes while summaries are arriving.

function renderRows(list) {
  const box = $('rows');
  if (!list.length) {
    render('rows', '<div class="emptymsg">' + (state.scanning ? '正在读取本机目录…' : '当前没有匹配的项目') + '</div>');
    return;
  }
  box.__html = null;
  const existing = new Map(Array.from(box.children, node => [node.dataset.id, node]));
  let cursor = box.firstElementChild;
  for (const item of list) {
    let row = existing.get(item.id);
    const fixed = JSON.stringify([
      item.name,
      item.path,
      item.active,
      item.reason,
      item.risk,
      item.size,
      item.private,
      item.unknown,
      item.group,
      item.branch,
      item.icon,
      item.origin,
      item.project,
      item.purpose,
      item.source,
      item.context?.source,
      item.context?.purpose,
      when(item),
      state.scanning,
      canMove(item),
      selected.has(item.id),
      group === 'worktree',
      treeFilter,
      item.treeCheck,
      item.artifactBytes,
      item.artifactCount,
      state.busy,
      item.manualAllowed
    ]);
    if (!row || row.__fixed !== fixed) {
      const focus = row?.contains(document.activeElement),
        pick = focus && document.activeElement.hasAttribute('data-select');
      const template = document.createElement('template');
      template.innerHTML = rowHTML(item);
      const next = template.content.firstElementChild;
      next.__fixed = fixed;
      if (row) {
        if (cursor === row) cursor = next;
        row.replaceWith(next);
        if (focus) ((pick && next.querySelector('[data-select]')) || next).focus({ preventScroll: true });
      }
      row = next;
    }
    if (row !== cursor) box.insertBefore(row, cursor);
    cursor = row.nextElementSibling;
    existing.delete(item.id);
    const brief = lineFor(item) || short(item.path);
    if (row.__text !== brief || row.__provider !== item.provider || row.__method !== item.method) {
      row.__text = brief;
      row.__provider = item.provider;
      row.__method = item.method;
      const tag = row.querySelector('.aiTag');
      tag.hidden = !validAI(item);
      tag.title = aiLabel(item);
      setText(row.querySelector('.brief>span'), brief);
    }
  }
  for (const node of existing.values()) node.remove();
}
let visibleScan = [];

function table() {
  const search = $('query').value.trim().toLowerCase(),
    sort = $('sort').value;
  const gain = item =>
    group === 'worktree'
      ? treeFilter === 'ready'
        ? item.private
        : hasArtifacts(item)
          ? item.artifactBytes || 0
          : 0
      : canMove(item) || manualItem(item)
        ? item.private
        : 0;
  const cmp = {
    smart: (a, b) => priority(b) - priority(a),
    old: (a, b) => (a.modified || Infinity) - (b.modified || Infinity),
    size: (a, b) => b.size - a.size,
    gain: (a, b) => gain(b) - gain(a)
  }[sort];
  const matches = item =>
    group !== 'worktree' ||
    ((!codexOnly || fromCodex(item)) &&
      (treeFilter === 'all' || (treeFilter === 'ready' ? readyTree(item) : hasArtifacts(item))));
  const list = state.items
    .filter(item => (group === 'all' || item.group === group) && matches(item) && matchesSearch(item))
    .sort((a, b) => cmp(a, b) || b.private - a.private || a.id.localeCompare(b.id));
  $('contextBar').hidden = group !== 'worktree';
  if (group === 'worktree') {
    const real = list.filter(it => it.branch);
    const activeFilter = { all: '全部工作树', ready: '可核对整树', artifacts: '可整理产物' }[treeFilter];
    render(
      'contextBar',
      '<button id="codexOnly" aria-pressed="' +
        codexOnly +
        '">' +
        ico('codex') +
        ' 只看 Codex</button><span>' +
        activeFilter +
        ' · ' +
        real.length +
        ' 棵　·　' +
        real.filter(item => item.changed || item.untracked).length +
        ' 棵有改动</span>' +
        (treeFilter !== 'all' || codexOnly || search ? '<button id="resetTrees">清除筛选</button>' : '') +
        '<span class="spacer"></span><span class="treeHint">保留整树时，也可单独核对产物</span>'
    );
  }
  $('dockerNote').hidden = group !== 'docker';
  $('dockerSummary').textContent = state.docker;
  visibleScan = list.filter(canForce);
  const matchesCount = visibleScan.filter(i => selected.has(i.id)).length;
  const master = $('pickVisible'),
    full = !!matchesCount && matchesCount === visibleScan.length;
  master.disabled = operation || state.scanning || state.busy || !visibleScan.length;
  master.classList.toggle('on', !!matchesCount);
  master.setAttribute('aria-pressed', full ? 'true' : matchesCount ? 'mixed' : 'false');
  master.title = (full ? '取消选择' : '全选当前筛选下的') + visibleScan.length + ' 项';
  master.innerHTML = matchesCount ? ico(full ? 'check' : 'minus') : '';
  renderRows(list);
}

function treeAction(item) {
  const disabled = state.scanning || state.busy ? ' disabled' : '';
  const button = (kind, label) =>
    '<button data-tree="' + kind + '" class="treeButton"' + disabled + '>' + label + '</button>';
  const files = hasArtifacts(item) ? button('files', '整理产物') : '';
  const tree = readyTree(item)
    ? button('ready', '核对整树')
    : ignoredTree(item) && !files
      ? button('ignored', '查看忽略项')
      : '';
  return (
    '<span class="treeActions">' +
    (files + tree || '<button class="treeWhy" data-tree="detail">查看原因' + ico('next') + '</button>') +
    '</span>'
  );
}

function rowHTML(item) {
  const on = selected.has(item.id),
    eligible = canForce(item);
  const label = labels(item);
  const icon = eligible
    ? '<button class="pick ' +
      (on ? 'on' : '') +
      '" data-select="' +
      item.id +
      '" aria-label="选择 ' +
      esc(label) +
      '" aria-pressed="' +
      on +
      '" ' +
      (state.scanning ? 'disabled' : '') +
      '>' +
      (on ? ico('check') : '') +
      '</button>'
    : '<span class="hint" title="引擎统计，不对应单独的可删除对象">' + ico('info') + '</span>';
  const marker = localUse(item).marker;
  const tag = marker ? '<em class="guess">' + marker + '</em>' : '';
  const treeID = item.group === 'worktree' && item.branch ? '<em class="treeID">' + esc(treeName(item)) + '</em>' : '';
  const suggestion = badge(item);
  const analyze =
    item.group === 'worktree'
      ? '<span class="right">' + ico('next') + '</span>'
      : '<button class="analyzeButton" data-analyze title="核对用途和移除影响，启用 API 后发送去标识信息" aria-label="AI 分析 ' +
        esc(label) +
        '">' +
        ico('spark') +
        ' AI 分析</button>';
  const actions = manualItem(item)
    ? '<span class="singleActions">' +
      analyze +
      '<button class="manualLink" data-manual aria-label="手动移除 ' +
      esc(label) +
      '" title="核对目录及影响，单独确认后才移到废纸篓" ' +
      (state.busy || state.scanning ? 'disabled' : '') +
      '>' +
      ico('trash') +
      '手动移除</button></span>'
    : analyze;
  const tail =
    group === 'worktree'
      ? '<span class="artifactSize">' +
        (treeFilter === 'ready'
          ? size(item.private)
          : hasArtifacts(item)
            ? size(item.artifactBytes) + '<small>' + item.artifactCount + ' 个文件</small>'
            : '—') +
        '</span>' +
        treeAction(item)
      : '<span class="save ' +
        ((!eligible && !manualItem(item)) || !item.private ? 'zero' : '') +
        '">' +
        (item.group !== 'docker' && item.size && !item.unknown ? size(item.private) : '—') +
        '</span>' +
        actions;
  return (
    '<div role="button" tabindex="0" class="cols row ' +
    (on ? 'chosen' : '') +
    '" data-id="' +
    item.id +
    '" title="' +
    esc(short(item.path) + ' · ' + (activityNote(item) || item.reason)) +
    '">' +
    icon +
    '<span class="name">' +
    appIcon(item.icon) +
    '<span class="nametext"><strong>' +
    treeID +
    tag +
    esc(label) +
    '</strong><small class="brief"><b class="aiTag">' +
    ico('spark') +
    ' AI</b><span></span></small></span></span>' +
    '<span class="ago">' +
    when(item) +
    '</span>' +
    suggestion +
    '<span class="alloc">' +
    size(item.size) +
    '</span>' +
    tail +
    '</div>'
  );
}

function toggle(id) {
  if (selected.has(id)) selected.delete(id);
  else if (canForce(rowsByID.get(id))) selected.add(id);
  selection();
  table();
}

function filterTrees(filter) {
  treeFilter = treeFilter === filter ? 'all' : filter;
  if (filter === 'all') {
    codexOnly = false;
    $('query').value = '';
  }
  $('rows').scrollTop = 0;
  paint();
}

function showTreeScope(filter) {
  $('query').value = '';
  codexOnly = false;
  treeFilter = filter;
  paint();
}

function bindFilters() {
  $('groups').innerHTML = Object.entries(groups)
    .map(
      ([id, name]) => '<button data-group="' + id + '" class="' + (id === group ? 'active' : '') + '">' + name + '</button>'
    )
    .join('');
  const groupViews = new Map();
  $('groups').onclick = e => {
    const btn = e.target.closest('[data-group]');
    if (!btn || !state || btn.dataset.group === group) return;
    groupViews.set(group, {
      treeFilter,
      codexOnly,
      query: $('query').value,
      sort: $('sort').value,
      scroll: $('rows').scrollTop
    });
    group = btn.dataset.group;
    const saved = groupViews.get(group);
    treeFilter = saved?.treeFilter || 'all';
    codexOnly = !!saved?.codexOnly;
    $('query').value = saved?.query || '';
    $('sort').value = saved?.sort || 'smart';
    $('groups')
      .querySelectorAll('button')
      .forEach(el => el.classList.toggle('active', el === btn));
    paint();
    $('rows').scrollTop = saved?.scroll || 0;
  };
  $('query').oninput = () => {
    if (state) {
      $('rows').scrollTop = 0;
      group === 'worktree' ? paint() : table();
    }
  };
  $('filterArtifacts').onclick = () => filterTrees('artifacts');
  $('filterReady').onclick = () => filterTrees('ready');
  $('contextBar').onclick = e => {
    if (e.target.closest('#codexOnly')) {
      codexOnly = !codexOnly;
      $('rows').scrollTop = 0;
      paint();
    } else if (e.target.closest('#resetTrees')) filterTrees('all');
  };
  $('pickVisible').onclick = () => {
    const unpick = visibleScan.every(i => selected.has(i.id));
    for (const item of visibleScan) {
      if (unpick) selected.delete(item.id);
      else selected.add(item.id);
    }
    selection();
    table();
  };
  $('clear').onclick = () => {
    selected.clear();
    selection();
    table();
  };
}

export { bindFilters, deep, group, low, paint, selection, showTreeScope, table, toggle, trees };
