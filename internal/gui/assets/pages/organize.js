import { $, closeDialog, feedback, modal, render, setText, show, toast } from '../core/dom.js';
import { dateTime, esc, size } from '../core/format.js';
import { ico } from '../core/icons.js';
import { operation, rowsByID, short, state } from '../core/session.js';
import { hasArtifacts, readyTree } from '../core/targets.js';
import { apiPost, createInspector, moveTemp, reveal } from './organize-dialogs.js';
import { areaSummary, countOf, groupTotal, lead, memberRow, mountInventory, number, sourceOf } from './organize-view.js';
import { providers, settings } from './providers.js';
import { artifactPreview, detail, treePreview } from '../scan/detail.js';

// The inventory has its own scan lifecycle. Keep temporary-file tickets and
// selections local to this page, separate from the main cleanup plan.

const root = $('organizePage'),
  update = $('organizeRefresh');
const pageSize = 50,
  maxSelect = 100;

const isTemp = () => area === 'temp';

const measured = it => isTemp() || (!it.main && !!it.treeID);

const manual = it => isTemp() && it.manual === true && !it.eligible && !!it.id;

const selectable = item => isTemp() && !!ticket && item.eligible && !item.manual && !!item.id;

const selectedFiles = () => items.filter(it => chosen.has(it.id) && selectable(it));

const current = () => inventory.groups.find(it => it.area === area && it.id === chosenGroup);

let area = 'code',
  scope = '',
  chosenGroup = '',
  ticket = '',
  filter = 'all',
  index = 0;
let inventory = { groups: [] },
  items = [],
  shown = [],
  chosen = new Set();
let visible = false,
  loading = false,
  detailsError = '',
  scanError = '',
  manualOnly = false;
let timer,
  scanVersion = 0,
  itemVersion = 0,
  request,
  watching,
  ready = false,
  dirty = true,
  lastPoll = 0;
const areas = new Map(),
  members = new Map(),
  insights = new Set();

function currentMember(group, it) {
  return visible && isTemp() && !inventory.scanning && group.id === chosenGroup && items.includes(it);
}

const memberPolicy = { isTemp, manual, measured, selectable };
const { inspect, previewOne } = createInspector({ ...memberPolicy, currentMember });
function mount() {
  mountInventory(root);
  root.addEventListener('click', click);
  $('orgRoot').onchange = () => {
    scope = $('orgRoot').value;
    chooseGroup('');
    paint();
  };
  $('orgQuery').oninput = () => paintGroups();
  $('orgOnlyEligible').onchange = () => {
    if (manualOnly) {
      manualOnly = false;
      filter = 'all';
      $('orgFilter').value = filter;
      index = 0;
    }
    paint();
    paintRows(true);
  };
  $('orgFind').oninput = () => {
    index = 0;
    paintRows(true);
  };
  $('orgFilter').onchange = () => {
    filter = $('orgFilter').value;
    if (manualOnly && filter !== 'manual') {
      manualOnly = false;
      paint();
    }
    index = 0;
    paintRows(true);
  };
  $('orgPagePick').onchange = e => togglePage(e.target.checked);
  $('orgRows').onchange = e => {
    if (!e.target.matches('[data-select-temp]')) return;
    const entry = shown[Number(e.target.dataset.selectTemp)];
    if (!entry || !selectable(entry)) return;
    if (e.target.checked && chosen.size < maxSelect) chosen.add(entry.id);
    else chosen.delete(entry.id);
    if (filter === 'selected') paintRows();
    else paintSelection();
  };
  update.onclick = () => {
    if (operation || state.scanning || state.busy || watching) return;
    onRescan();
    changed();
    check(true);
  };
}

function paint() {
  for (const button of root.querySelectorAll('[data-area]')) {
    const html = areaSummary(button.dataset.area, inventory);
    if (button.__html !== html) button.innerHTML = button.__html = html;
    button.setAttribute('aria-pressed', button.dataset.area === area);
  }
  const temps = inventory.groups.filter(g => g.area === 'temp');
  const individual = groupTotal(temps, 'manual');
  if (!individual) manualOnly = false;
  const quick = $('orgShowManual');
  quick.hidden = !individual;
  quick.setAttribute('aria-pressed', manualOnly);
  quick.title = manualOnly ? '显示全部临时项' : '仅查看需单独确认的临时项，不会选中任何文件';
  render(
    'orgShowManual',
    '<span class="org-area-value"><strong>' +
      size(groupTotal(temps, 'manualBytes')) +
      '</strong>' +
      '<span>单独确认 ' +
      number(individual) +
      ' 项 · 独占</span></span>' +
      ico('next')
  );
  update.disabled = inventory.scanning || operation || state.scanning || state.busy;
  update.classList.toggle('spin', !!inventory.scanning);
  setText(update.querySelector('span'), inventory.scanning ? '正在归类' : '刷新归类');
  const note = root.querySelector('.org-notice'),
    error = scanError || inventory.error;
  note.hidden = !error;
  setText(note, error || '');
  const groups = inventory.groups.filter(g => g.area === area);
  const roots = [...new Set(groups.map(sourceOf).filter(Boolean))].sort();
  if (scope && !roots.includes(scope)) scope = '';
  setText($('orgHeading'), isTemp() ? '临时区分类' : '仓库与目录');
  const aiCount = groups.filter(g => g.ai).length;
  setText($('orgPhase'), inventory.scanning ? '扫描中…' : countOf(groups, '组'));
  render(
    'orgRoot',
    '<option value="">全部来源' +
      (isTemp() ? ' · /tmp 与 $TMPDIR' : '') +
      '</option>' +
      roots.map(path => '<option value="' + esc(path) + '">' + esc(short(path)) + '</option>').join('')
  );
  $('orgRoot').value = scope;
  render(
    'orgSources',
    '<span>' +
      ico('spark') +
      ' ' +
      (aiCount ? number(aiCount) + ' 组有 AI 判断' : '本机规则归类') +
      '</span>' +
      (inventory.finished && !inventory.scanning ? '<span>' + dateTime(inventory.finished) + '</span>' : '')
  );
  paintGroups();
}

function paintGroups() {
  const q = $('orgQuery').value.trim().toLowerCase();
  $('orgEligibleGroups').hidden = !isTemp();
  const limited = isTemp() && $('orgOnlyEligible').checked;
  const groups = inventory.groups
    .filter(
      g =>
        g.area === area &&
        (!manualOnly || g.manual > 0) &&
        (!limited || g.eligible > 0 || g.manual > 0) &&
        (!scope || sourceOf(g) === scope) &&
        (!q || [g.title, g.subtitle, g.root, g.kind].join(' ').toLowerCase().includes(q))
    )
    .sort((a, b) => b.size - a.size || b.count - a.count || a.id.localeCompare(b.id));
  setText($('orgVisibleCount'), countOf(groups, '组'));
  if (!groups.some(g => g.id === chosenGroup)) {
    chooseGroup(groups[0]?.id || '');
    $('orgGroups').scrollTop = 0;
  }
  const maxBytes = groups[0]?.size || 0;
  const markup = groups
    .map(g => {
      const width = maxBytes ? Math.min(100, Math.max(0, (100 * g.size) / maxBytes)) : 0;
      return (
        '<button class="org-group" data-org-group="' +
        esc(g.id) +
        '" aria-pressed="' +
        (chosenGroup === g.id) +
        '">' +
        '<span class="org-flex"><b title="' +
        esc(g.title) +
        '">' +
        esc(g.title) +
        '</b><strong>' +
        (g.size ? size(g.size) : number(g.count) + ' 项') +
        '</strong></span>' +
        '<span class="org-flex org-origin"><span title="' +
        esc(sourceOf(g)) +
        '">' +
        esc(short(sourceOf(g))) +
        '</span><span>' +
        (g.size ? number(g.count) + ' 项 · ' : '') +
        (g.manual
          ? '单独确认 ' + number(g.manual)
          : g.eligible
            ? (isTemp() ? '可批选 ' : '可核对 ') + number(g.eligible)
            : g.artifacts
              ? '可核对产物'
              : '仅查看') +
        '</span></span>' +
        '<span class="org-bar"><i style="width:' +
        width +
        '%"></i></span></button>'
      );
    })
    .join('');
  const activeId = document.activeElement?.dataset.orgGroup;
  render(
    'orgGroups',
    markup || '<div class="org-empty">' + (inventory.scanning ? '正在读取目录…' : '没有匹配的分组') + '</div>'
  );
  if (activeId && document.activeElement?.dataset.orgGroup !== activeId) {
    for (const button of $('orgGroups').children)
      if (button.dataset.orgGroup === activeId) button.focus({ preventScroll: true });
  }
  const group = current();
  render('orgLead', group ? lead(group) : '');
  if (group && insights.has(group.id)) {
    $('orgInsight').disabled = true;
    setText($('orgInsight'), '分析中…');
  }
  $('orgTools').hidden = $('orgFoot').hidden = !group || loading || !!detailsError || inventory.scanning;
  if (!group || loading || detailsError || inventory.scanning) paintRows();
}

function switchArea(next) {
  areas.set(area, {
    scope,
    chosenGroup,
    manualOnly,
    query: $('orgQuery').value,
    limited: $('orgOnlyEligible').checked,
    scroll: $('orgGroups').scrollTop
  });
  chooseGroup('');
  const saved = areas.get(next);
  area = next;
  scope = saved?.scope || '';
  manualOnly = !!saved?.manualOnly;
  $('orgQuery').value = saved?.query || '';
  $('orgOnlyEligible').checked = !!saved?.limited;
  if (saved?.chosenGroup) chooseGroup(saved.chosenGroup);
  paint();
  $('orgGroups').scrollTop = saved?.scroll || 0;
}

// The group ID belongs to a single inventory. Cached data may outlive its
// ten-minute move ticket. Renew only when the user requests a preview.

function readMembers(id, entry) {
  if (entry.pending) return entry.pending;
  const expires = Date.now() + 10 * 60 * 1000;
  entry.pending = apiPost('/group', { id })
    .then(data => {
      if (entry.data && (!data.ticket || JSON.stringify(entry.data.items) !== JSON.stringify(data.items || []))) {
        entry.chosen.clear();
        entry.data = null;
        throw Error('分组已变化，请刷新归类后重新选择。');
      }
      entry.data = { items: data.items || [], ticket: data.ticket || '', expires };
      return entry.data;
    })
    .finally(() => {
      entry.pending = null;
    });
  return entry.pending;
}

function chooseGroup(id) {
  if (id === chosenGroup) return;
  const previous = members.get(chosenGroup);
  if (previous) Object.assign(previous, { index, filter, find: $('orgFind').value, scroll: $('orgRows').scrollTop });
  const entry = members.get(id) || { chosen: new Set() };
  if (id) members.set(id, entry);
  chosenGroup = id;
  index = entry.index || 0;
  filter = manualOnly ? 'manual' : entry.filter || 'all';
  ticket = '';
  items = [];
  shown = [];
  chosen = entry.chosen;
  detailsError = '';
  const version = ++itemVersion;
  $('orgFind').value = entry.find || '';
  $('orgFind').placeholder = isTemp() ? '搜索临时项' : '搜索名称、分支或用途';
  const options = isTemp()
    ? [
        ['eligible', '可批选'],
        ['manual', '单独确认'],
        ['protected', '受保护'],
        ['selected', '已选']
      ]
    : [
        ['eligible', '可核对整树'],
        ['artifacts', '有可整理产物'],
        ['protected', '受保护'],
        ['dirty', '有改动'],
        ['active', '活跃']
      ];
  render(
    'orgFilter',
    '<option value="all">全部项目</option>' +
      options.map(([id, title]) => '<option value="' + id + '">' + title + '</option>').join('')
  );
  $('orgFilter').value = filter;
  loading = !!id && !inventory.scanning;
  if (!loading) return;
  function apply(data) {
    items = data.items;
    ticket = data.ticket;
    loading = false;
    paintRows();
    $('orgRows').scrollTop = entry.scroll || 0;
  }
  if (entry.data && !entry.pending) return apply(entry.data);
  readMembers(id, entry)
    .then(data => {
      if (version === itemVersion) apply(data);
    })
    .catch(error => {
      if (version === itemVersion) detailsError = error.message;
    })
    .finally(() => {
      if (version !== itemVersion) return;
      loading = false;
      paintGroups();
    });
}

function match(it) {
  switch (filter) {
    case 'eligible':
      return it.eligible && (isTemp() || !it.active) && !it.manual;
    case 'manual':
      return manual(it);
    case 'protected':
      return (!isTemp() && it.active) || (!it.eligible && !manual(it));
    case 'artifacts':
      return it.artifactBytes > 0 && !it.active;
    case 'active':
      return it.active;
    case 'dirty':
      return it.dirty;
    case 'selected':
      return chosen.has(it.id);
    default:
      return true;
  }
}

function paintRows(reset = false) {
  const msg =
    detailsError || (inventory.scanning ? '正在扫描分组…' : loading ? '正在加载明细…' : !current() ? '请选择左侧分组' : '');
  if (msg) {
    render(
      'orgRows',
      '<div class="org-empty">' +
        esc(msg) +
        (detailsError ? '<button class="mini" id="orgRetry">重试</button>' : '') +
        '</div>'
    );
    return;
  }
  const query = $('orgFind').value.trim().toLowerCase();
  const list = items.filter(
    it =>
      match(it) &&
      (!query ||
        [it.name, it.path, it.kind, it.reason, it.branch, it.purpose, it.head].join(' ').toLowerCase().includes(query))
  );
  const pages = Math.max(1, Math.ceil(list.length / pageSize));
  index = Math.max(0, Math.min(index, pages - 1));
  shown = list.slice(index * pageSize, (index + 1) * pageSize);
  setText($('orgMatched'), number(list.length) + ' 项');
  setText($('orgPaging'), index + 1 + ' / ' + pages);
  $('orgPrev').disabled = !index;
  $('orgNext').disabled = index + 1 >= pages;
  $('orgPageLabel').hidden = !isTemp() || filter === 'manual' || !current()?.eligible;
  render(
    'orgRows',
    shown.map((it, i) => memberRow(it, i, memberPolicy)).join('') || '<div class="org-empty">没有匹配的项目</div>'
  );
  if (reset) $('orgRows').scrollTop = 0;
  paintSelection();
}

function paintSelection() {
  const pick = $('orgPagePick'),
    set = shown.filter(selectable);
  const included = set.filter(it => chosen.has(it.id)).length;
  pick.checked = set.length > 0 && included === set.length;
  pick.indeterminate = included > 0 && !pick.checked;
  pick.disabled = !set.length || (chosen.size === maxSelect && !included);
  for (const input of $('orgRows').querySelectorAll('[data-select-temp]')) {
    const it = shown[Number(input.dataset.selectTemp)];
    input.checked = chosen.has(it.id);
    input.disabled = !selectable(it) || (!input.checked && chosen.size >= maxSelect);
  }
  $('orgClear').hidden = !chosen.size;
  const single = isTemp() && !chosen.size && (filter === 'manual' || (!current()?.eligible && current()?.manual));
  $('orgReview').hidden = !isTemp() || single;
  $('orgReview').disabled = !chosen.size || !ticket || loading || inventory.scanning || operation;
  const selection =
    !ticket && items.some(it => it.eligible)
      ? '未取得核对凭据，请刷新归类。'
      : '已选 ' + chosen.size + ' / ' + maxSelect + ' 项 · 独占 ' + size(groupTotal(selectedFiles(), 'private'));
  setText(
    $('orgSelection'),
    single
      ? '请逐个点击「手动移除」，核对完整路径及目录名。'
      : isTemp()
        ? selection
        : '仅计额外工作树，整树与产物独占量不相加'
  );
}

function togglePage(on) {
  for (const it of shown.filter(selectable)) {
    if (!on) chosen.delete(it.id);
    else if (chosen.size < maxSelect) chosen.add(it.id);
    else if (!chosen.has(it.id)) {
      toast('单次最多核对 100 项，已保留先前选择');
      break;
    }
  }
  if (filter === 'selected') paintRows();
  else paintSelection();
}

async function review() {
  const group = current(),
    entry = members.get(chosenGroup),
    version = itemVersion;
  if (operation || state.scanning || state.busy || !isTemp() || !group || !entry?.data || !ticket || entry.pending) return;
  if (Date.now() >= entry.data.expires) {
    $('orgReview').disabled = true;
    try {
      const data = await readMembers(group.id, entry);
      if (itemVersion !== version) return;
      ticket = data.ticket;
      if (!visible) return;
    } catch (error) {
      if (itemVersion === version && !entry.data) ticket = '';
      return toast(error.message);
    } finally {
      if (version === itemVersion) paintSelection();
    }
  }
  const files = selectedFiles(),
    confirm = ticket;
  if (!files.length || files.length > maxSelect) return;
  const rows = files
    .map(
      it =>
        '<div class="org-preview-row"><div><bdi>' +
        esc(it.path) +
        '</bdi><small>' +
        esc(it.reason) +
        '</small></div><span>独占 ' +
        size(it.private) +
        '</span></div>'
    )
    .join('');
  show(
    '核对 ' + files.length + ' 个临时项 · 独占 ' + size(groupTotal(files, 'private')),
    '<strong>' +
      esc(group.title) +
      '　·　' +
      esc(sourceOf(group)) +
      '</strong>' +
      '<p class="confirmtext">移动目录会连同内部文件一起移走。临时文件可能用于恢复会话、继续下载或排查问题。请确认相关任务已结束，且没有唯一副本。</p>' +
      rows +
      '<label class="agree fileConsent"><input type="checkbox" id="orgConsent">我已核对以上所有路径，确认不再需要这些临时项。</label>',
    [
      ['返回选择', closeDialog],
      [
        '移至废纸篓',
        async () => {
          if (operation || !$('orgConsent')?.checked) return;
          if (Date.now() >= entry.data.expires) return feedback('核对已过期，请返回选择并重新预览。');
          if (ticket !== confirm || group.id !== chosenGroup || inventory.scanning || !files.every(selectable))
            return feedback('分组已更新，请返回重新选择。');
          await moveTemp('/move', { id: group.id, ids: files.map(it => it.id), confirm });
        },
        'gold',
        'trash'
      ]
    ]
  );
  modal.classList.add('wide');
  const submit = $('modalFoot').lastElementChild;
  submit.disabled = true;
  $('orgConsent').onchange = e => (submit.disabled = !e.target.checked);
}

async function click(event) {
  const button = event.target.closest('button');
  if (!button || button.disabled) return;
  const data = button.dataset;
  if (data.area) {
    if (area === data.area && !manualOnly) return;
    if (area === data.area && manualOnly) return $('orgShowManual').click();
    return switchArea(data.area);
  }
  if (data.orgGroup) {
    chooseGroup(data.orgGroup);
    paintGroups();
    return;
  }
  switch (button.id) {
    case 'orgInsight': {
      const g = current(),
        payload = providers.payload();
      if (!g || insights.has(g.id)) return;
      if (!payload) return settings();
      insights.add(g.id);
      button.disabled = true;
      setText(button, '分析中…');
      try {
        const value = await apiPost('/insight', { id: g.id, ...payload });
        if (value.id === g.id) Object.assign(g, value);
      } catch (error) {
        toast(error.message);
      } finally {
        insights.delete(g.id);
        if (current() === g) {
          paint();
          $('orgInsight').disabled = false;
          setText($('orgInsight'), g.ai ? '重新分析' : '分析本组');
        }
      }
      return;
    }
    case 'orgShowManual': {
      if (!isTemp()) {
        switchArea('temp');
        manualOnly = false;
      }
      manualOnly = !manualOnly;
      area = 'temp';
      scope = '';
      $('orgQuery').value = '';
      $('orgFind').value = '';
      $('orgOnlyEligible').checked = false;
      index = 0;
      filter = manualOnly ? 'manual' : 'all';
      $('orgFilter').value = filter;
      paint();
      paintRows(true);
      return;
    }
    case 'orgRetry': {
      const id = chosenGroup;
      chooseGroup('');
      chooseGroup(id);
      paintGroups();
      return;
    }
    case 'orgPrev':
      index--;
      paintRows(true);
      return;
    case 'orgNext':
      index++;
      paintRows(true);
      return;
    case 'orgClear':
      chosen.clear();
      paintRows();
      return;
    case 'orgReview':
      review();
      return;
  }
  const it = shown[Number(data.pos)];
  if (!it) return;
  if (data.orgAction === 'analyze' && isTemp()) {
    inspect(it, current());
    $('orgAnalyze').click();
    return;
  }
  if (data.orgAction === 'manual' && manual(it)) return previewOne(it, current());
  if (data.orgAction === 'reveal') {
    button.disabled = true;
    try {
      await reveal(it, current());
    } catch (error) {
      toast(error.message);
    } finally {
      button.disabled = false;
    }
    return;
  }
  if (data.orgAction === 'detail' && (isTemp() || it.main || !it.treeID || !rowsByID.has(it.treeID)))
    return inspect(it, current());
  const tree = rowsByID.get(it.treeID);
  if (!tree || tree.group !== 'worktree' || tree.path !== it.path) return toast('工作树状态已更新，请刷新归类');
  if (data.orgAction === 'detail') detail(tree.id);
  if (it.main || it.active) return;
  if (data.orgAction === 'tree' && it.eligible && readyTree(tree)) treePreview(tree);
  if (data.orgAction === 'artifacts' && it.artifactBytes && hasArtifacts(tree)) artifactPreview(tree);
}

// Auto review and the inventory page share this read. Switching pages never
// issues a second scan or cancels a request that another view still needs.

function read(force = false) {
  if (request) return request;
  if (!force && (ready || (lastPoll && Date.now() - lastPoll < 800))) return Promise.resolve(inventory);
  const version = scanVersion;
  request = apiPost('', force ? { confirm: 'refresh' } : {})
    .then(data => {
      if (version !== scanVersion) throw Error('归类已更新，请重新核对。');
      inventory = { ...data, groups: data.groups || [] };
      ready = !data.scanning;
      lastPoll = Date.now();
      scanError = '';
      dirty = true;
      return inventory;
    })
    .finally(() => {
      if (version === scanVersion) request = null;
    });
  return request;
}

function changed() {
  clearTimeout(timer);
  timer = null;
  scanVersion++;
  itemVersion++;
  request = watching = null;
  lastPoll = 0;
  ready = false;
  dirty = true;
  scanError = '';
  members.clear();
  areas.clear();
  insights.clear();
  inventory = { groups: [], scanning: true };
  if (root.childElementCount) {
    chooseGroup('');
    if (visible) paint();
  }
}

function check(force = false) {
  if (!visible || watching) return;
  clearTimeout(timer);
  timer = null;
  if (!ready && (!inventory.scanning || dirty)) {
    inventory.scanning = true;
    paint();
    dirty = false;
  }
  if (state.scanning || state.busy || operation) return;
  const version = scanVersion;
  watching = read(force)
    .catch(error => {
      if (version !== scanVersion) return;
      scanError = error.message;
      inventory.scanning = false;
      dirty = true;
    })
    .finally(() => {
      if (version !== scanVersion) return;
      watching = null;
      if (!visible) return;
      paint();
      dirty = false;
      if (inventory.scanning) timer = setTimeout(() => check(false), 950);
    });
}

function observe() {
  if (!visible || watching) return;
  if (ready || scanError) {
    if (dirty) {
      paint();
      dirty = false;
    }
    update.disabled = operation || state.busy || state.scanning;
    return;
  }
  if (!timer) check();
}
let onRescan;
const kuriOrganize = {
  onRefresh(handler) {
    onRescan = handler;
  },
  open() {
    if (!root.childElementCount) mount();
    visible = true;
    observe();
  },
  close() {
    visible = false;
    clearTimeout(timer);
    timer = null;
  },
  changed,
  observe,
  read
};

export { kuriOrganize };
