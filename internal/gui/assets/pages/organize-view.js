import { esc, size, when } from '../core/format.js';
import { ico } from '../core/icons.js';
import { rowsByID, short } from '../core/session.js';
import { hasArtifacts, readyTree } from '../core/targets.js';
import { providers } from './providers.js';

const number = n => Number(n || 0).toLocaleString('zh-CN');

const groupTotal = (list, key) => list.reduce((n, it) => n + (it[key] || 0), 0);

const countOf = (list, noun) => number(list.length) + ' ' + noun;
const sourceOf = g => (g.area === 'temp' ? g.root || g.subtitle : g.subtitle || g.root || '');

function mountInventory(root) {
  root.innerHTML = `
  <div class="org-switch">
   <button data-area="code" aria-pressed="true"></button>
   <div class="org-temp-summary">
    <button data-area="temp" aria-pressed="false"></button>
    <button id="orgShowManual" aria-pressed="false" hidden></button>
   </div>
  </div>
  <div class="org-notice" role="status" hidden></div>
  <div class="org-layout">
   <aside class="org-side">
    <div class="org-filters">
     <div class="org-flex"><h2 id="orgHeading"></h2><span class="spacer"></span><span id="orgPhase" role="status"></span></div>
     <select id="orgRoot" aria-label="按来源目录筛选"></select>
     <label class="search">${ico('search')}<input id="orgQuery" type="search" placeholder="搜索分组或路径" aria-label="搜索分组或路径"></label>
     <label id="orgEligibleGroups" hidden><input type="checkbox" id="orgOnlyEligible">只看可核对的分组<span class="spacer"></span><span id="orgVisibleCount"></span></label>
    </div>
    <div id="orgGroups"></div>
    <div id="orgSources"></div>
   </aside>
   <section class="org-inspector" aria-label="分组明细">
    <div id="orgLead"></div>
    <div id="orgTools" class="org-flex">
     <label class="search">${ico('search')}<input type="search" id="orgFind" aria-label="搜索组内项目"></label>
     <select id="orgFilter" aria-label="筛选组内项目"></select>
     <div class="spacer"></div>
     <label id="orgPageLabel"><input type="checkbox" id="orgPagePick">选择本页可批选项</label>
     <span id="orgMatched"></span>
    </div>
    <div id="orgRows"></div>
    <div class="org-foot org-flex" id="orgFoot">
     <div id="orgSelection" aria-live="polite"></div>
     <button class="link" id="orgClear">清空</button>
     <div class="spacer"></div>
     <button class="mini" id="orgPrev" aria-label="上一页">${ico('next')}</button>
     <span id="orgPaging"></span>
     <button class="mini" id="orgNext" aria-label="下一页">${ico('next')}</button>
     <button class="gold" id="orgReview">预览所选</button>
    </div>
   </section>
  </div>`;
}
function areaSummary(type, inventory) {
  const temp = type === 'temp',
    groups = inventory.groups.filter(g => g.area === type);
  const count = groupTotal(groups, 'count'),
    eligible = groupTotal(groups, 'eligible');
  const summary = temp ? '系统与用户临时区' : '按仓库和目录关联归类';
  const side = temp
    ? number(groupTotal(groups, 'empty')) + ' 个空目录'
    : number(groupTotal(groups, 'artifacts')) + ' 棵有可核对产物';
  const amount = groupTotal(groups, 'private');
  return (
    '<span class="org-mark">' +
    ico(temp ? 'clock' : 'git') +
    '</span><span class="org-area-copy">' +
    '<strong>' +
    (temp ? '临时文件' : '代码目录') +
    '</strong><span>' +
    (groups.length ? number(count) + ' 项 · ' + side : summary) +
    '</span>' +
    '</span>' +
    '<span class="org-area-value"><strong>' +
    (groups.length && (temp || eligible) ? size(amount) : '—') +
    '</strong><span>' +
    (temp ? '可批选' : '可核对整树') +
    ' ' +
    number(eligible) +
    ' 项 · 独占</span></span>'
  );
}

function lead(g) {
  const temp = g.area === 'temp';
  const title = g.title || '未命名分组';
  const source = g.ai ? providers.label(g.provider) + ' · AI 摘要' : '基础规则';
  const hint = temp
    ? g.empty === g.count
      ? '空目录只计数量，移走前确认没有程序依赖该路径。'
      : g.manual
        ? '需单独确认的目录可能包含工作成果，移除前请核实全部内容。'
        : g.eligible
          ? '先检查可批选项，确认相关任务已经结束。'
          : '此组只供查看，先核对保护原因。'
    : g.artifacts
      ? '优先核对构建产物，保留有改动的工作副本。'
      : g.eligible
        ? '可逐棵核对工作树，先确认本地改动和忽略项。'
        : '此组只供查看，先核对仓库状态。';
  const stats = [
    [temp ? '临时项占用' : '工作树占用', temp || g.size ? size(g.size) : '—'],
    ['已保护', number(g.protected) + ' 项'],
    temp ? ['临时项', number(g.count) + ' 项'] : ['活跃会话关联', number(g.active) + ' 项'],
    [temp ? '可批选' : '可核对整树', number(g.eligible) + ' 项' + (g.eligible ? ' · ' + size(g.private) : '')]
  ];
  const evidence = temp
    ? [
        '空目录 ' + number(g.empty) + ' 个',
        g.manual ? '单独确认 ' + number(g.manual) + ' 项 · 独占 ' + size(g.manualBytes) : ''
      ].filter(Boolean)
    : [
        '有改动 ' + number(g.dirty) + ' 棵',
        '含忽略项 ' + number(g.ignored) + ' 棵',
        '可核对产物 ' + number(g.artifacts) + ' 棵' + (g.artifacts ? ' · ' + size(g.artifactBytes) : '')
      ];
  const origin = temp && sourceOf(g) !== g.subtitle && g.subtitle ? sourceOf(g) + ' · ' + g.subtitle : sourceOf(g);
  return (
    '<div class="org-title org-flex">' +
    ico(temp ? 'folder' : 'git') +
    '<h2 title="' +
    esc(title) +
    '">' +
    esc(title) +
    '</h2><span title="' +
    esc(origin) +
    '">' +
    esc(short(origin)) +
    '</span><button id="orgInsight" class="mini org-analyze" title="仅发送通用用途和空间区间">' +
    ico('spark') +
    (g.ai ? '重新分析' : '分析本组') +
    '</button></div>' +
    '<div class="org-stats">' +
    stats.map(([k, v]) => '<div><span>' + k + '</span><b>' + v + '</b></div>').join('') +
    '</div>' +
    '<div class="org-inference ' +
    (g.ai ? 'model' : '') +
    '"><div class="org-flex">' +
    ico(g.ai ? 'spark' : 'info') +
    '<strong>' +
    esc(source) +
    '</strong><span class="spacer"></span><span>' +
    evidence.join('　') +
    '</span></div>' +
    '<p>' +
    esc(g.ai || g.hint || hint) +
    '</p>' +
    (g.reason && g.ai !== g.reason ? '<small>本机依据　' + esc(g.reason) + '</small>' : '') +
    '</div>'
  );
}

function memberRow(it, i, { isTemp, selectable, manual, measured }) {
  const temp = isTemp(),
    can = selectable(it);
  const tree = !temp && !it.main && it.treeID ? rowsByID.get(it.treeID) : null;
  const checkbox = temp
    ? '<input type="checkbox" data-select-temp="' +
      i +
      '" aria-label="选择 ' +
      esc(it.name) +
      '" ' +
      (can ? '' : 'disabled') +
      '>'
    : '';
  const label =
    !temp && it.active
      ? '活跃'
      : manual(it)
        ? '单独确认'
        : !temp && it.main
          ? '主仓库'
          : it.dirty
            ? '有改动'
            : it.eligible
              ? temp
                ? '可批选'
                : '可核对整树'
              : it.treeID
                ? '保留整树'
                : temp
                  ? '已保护'
                  : '仅查看';
  const status =
    '<span class="badge ' +
    (manual(it) ? 'org-individual' : it.eligible && (temp || !it.active) ? 'review' : 'keep') +
    '">' +
    label +
    '</span>';
  const ref = [it.branch, it.head?.slice(0, 8), it.purpose].filter(Boolean).join(' · ');
  const title =
    '<button class="org-inspect" data-org-action="detail" data-pos="' +
    i +
    '" title="' +
    esc(it.path) +
    '"><bdi>' +
    esc(it.name || short(it.path)) +
    '</bdi></button>';
  const actions = [];
  const button = (action, title, style = '') =>
    '<button class="mini ' + style + '" data-org-action="' + action + '" data-pos="' + i + '">' + title + '</button>';
  if (temp) actions.push(button('analyze', ico('spark') + ' AI 分析', 'org-analyze'));
  if (manual(it)) actions.push(button('manual', '手动移除', 'org-review'));
  if (!manual(it) && (!tree || temp)) actions.push(button('reveal', ico('folder') + ' 访达'));
  if (tree && !temp) {
    if (!it.active && !it.main && it.artifactBytes && hasArtifacts(tree))
      actions.push(button('artifacts', '整理产物', 'org-review'));
    if (!it.active && !it.main && it.eligible && readyTree(tree)) actions.push(button('tree', '核对整树', 'org-review'));
    actions.push(button('detail', '详情'));
  }
  const notes = [ref, it.reason]
    .filter(Boolean)
    .map(value => '<small>' + esc(value) + '</small>')
    .join('');
  return (
    '<div class="org-row">' +
    checkbox +
    '<div class="org-copy"><div class="org-flex">' +
    title +
    status +
    '</div>' +
    '<span class="org-path" title="' +
    esc(it.path) +
    '">' +
    esc(short(it.path)) +
    '</span>' +
    notes +
    (it.artifactBytes && !it.active ? '<small class="org-artifact">产物独占 ' + size(it.artifactBytes) + '</small>' : '') +
    '</div><div class="org-bytes">' +
    (measured(it) ? '<b>' + size(it.size) + '</b><span>独占 ' + size(it.private) + '</span>' : '<span>未计量</span>') +
    '<span>' +
    when(it) +
    '</span></div>' +
    (actions.length ? '<div class="org-row-actions">' + actions.join('') + '</div>' : '') +
    '</div>'
  );
}

export { areaSummary, countOf, groupTotal, lead, memberRow, mountInventory, number, sourceOf };
