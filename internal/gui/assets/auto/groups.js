import { esc, size, when } from '../core/format.js';
import { appIcon, ico } from '../core/icons.js';
import { rowsByID, short } from '../core/session.js';
import { canForce } from '../core/targets.js';
import { providers } from '../pages/providers.js';

const reviewLabels = { all: '全部', yes: '推荐清理', maybe: '需复核', manual: '手动删除', hold: '仅分析', picked: '已选' };
const icons = { cache: 'cache', artifact: 'git', temp: 'folder', protected: 'guard' };
const kinds = { cache: '缓存', artifact: '工作树产物', temp: '临时项', protected: '受保护' };

const n = x => Number(x || 0).toLocaleString('zh-CN');

const total = (items, key = 'private') => items.reduce((s, r) => s + Math.max(0, Number(r[key]) || 0), 0);

function rank(r) {
  if (r.kind === 'protected' && r.force === true && r.itemID && canForce(rowsByID.get(r.itemID))) return 'manual';
  if (!['cache', 'artifact', 'temp'].includes(r.kind) || !r.id || !r.path) return 'hold';
  // An explicit server recommendation is required. Logs and other work
  // products are never preselected, regardless of any AI description.
  if (r.selected !== true) return 'maybe';
  if (r.kind === 'artifact' && !['工具缓存', '下载包', '下载分片'].includes(r.tag)) return 'maybe';
  if (r.kind === 'temp' && !['应用缓存', '构建产物'].includes(r.tag)) return 'maybe';
  return 'yes';
}
const order = { yes: 0, maybe: 1, manual: 2, hold: 3 };
function commonFolder(rows) {
  let parts = (rows[0].path || '').split('/').slice(0, -1);
  for (const row of rows) {
    const p = (row.path || '').split('/');
    let i = 0;
    while (i < parts.length && i < p.length - 1 && parts[i] === p[i]) i++;
    parts.length = i;
  }
  return parts.join('/');
}

function collect(rows) {
  const byTask = new Map();
  for (const [index, r] of rows.entries()) {
    const bucket = rank(r),
      merge = r.kind === 'artifact' || r.kind === 'temp';
    // Never combine unrelated projects by name. Without a stable source,
    // only merge like temporary items in the very same physical folder.
    const source =
      r.itemID || (r.kind === 'temp' && r.owner ? JSON.stringify([r.owner, (r.path || '').split('/').slice(0, -1)]) : null);
    const key =
      merge && source ? JSON.stringify([r.kind, bucket, source, r.purpose, r.impact]) : JSON.stringify(['row', index]);
    if (!byTask.has(key)) byTask.set(key, { key, bucket, items: [] });
    byTask.get(key).items.push(r);
  }
  const result = [...byTask.values()];
  for (const g of result) {
    g.items.sort((a, b) => b.private - a.private);
    const r = g.items[0],
      multi = g.items.length > 1;
    g.name = (multi ? r.purpose || kinds[r.kind] : r.name) || r.owner || kinds[r.kind] || '待核对项目';
    g.owner = r.owner && r.owner !== g.name ? r.owner : '';
    g.path = multi ? commonFolder(g.items) : r.path;
    g.bytes = total(g.items);
    g.allocated = total(g.items, 'size');
    g.modified = Math.max(0, ...g.items.map(r => r.modified || 0));
  }
  result.sort((a, b) => order[a.bucket] - order[b.bucket] || b.bytes - a.bytes || b.allocated - a.allocated);
  result.forEach((g, i) => (g.index = i));
  return result;
}

function selector(g, options, i = -1) {
  const { checked, locked, ready } = options;
  if (g.bucket === 'hold') return '<span class="au-guard" title="不自动勾选，可在详情核对操作">' + ico('info') + '</span>';
  if (!ready) return '';
  const list = i < 0 ? g.items : [g.items[i]],
    count = list.filter(r => checked.has(r.id)).length;
  return (
    '<input class="au-tick" type="checkbox" aria-label="选择 ' +
    esc(i < 0 ? g.name : list[0].name) +
    '" data-group-index="' +
    g.index +
    '" data-entry="' +
    i +
    '" ' +
    (count === list.length ? 'checked' : count ? 'data-partial' : '') +
    (locked ? ' disabled' : '') +
    '>'
  );
}

const pathText = path => (path ? '<bdi class="au-path" title="' + esc(path) + '">' + esc(short(path)) + '</bdi>' : '');

function aiText(r) {
  if (!r.ai || r.provider === 'rules' || !r.provider) return '';
  return (
    '<div class="au-ai">' +
    ico('spark') +
    '<b>' +
    esc(providers.label(r.provider)) +
    '</b><span>' +
    esc(r.ai) +
    '</span></div>'
  );
}

function canInspect(g, ready, locked) {
  const id = g?.items[0]?.itemID;
  return ready && !locked && ['manual', 'hold'].includes(g?.bucket) && g.items.length === 1 && id && rowsByID.has(id);
}

function groupHTML(g, options) {
  const { checked, expanded, ready, locked } = options;
  const r = g.items[0],
    multi = g.items.length > 1,
    open = expanded.has(g.key);
  const maybe = g.bucket === 'maybe',
    hold = g.bucket === 'hold',
    manual = g.bucket === 'manual';
  const tree = manual && r.tag === 'worktree',
    volume = manual && r.tag === 'docker';
  const forceButton =
    manual && ready
      ? '<button class="au-force" data-force-index="' +
        g.index +
        '" ' +
        (locked ? 'disabled' : '') +
        '>' +
        (tree ? '删除整树' : volume ? '删除此卷' : '强制删除') +
        '</button>'
      : '';
  const uniqueReason = g.items.every(i => i.reason === r.reason);
  const why = uniqueReason ? r.reason : maybe ? '可能包含唯一副本，展开核对每项用途。' : '展开查看各项依据。';
  const commonAI = g.items.every(i => i.ai === r.ai && i.provider === r.provider);
  const selected = g.items.filter(r => checked.has(r.id)),
    count = selected.length;
  const tag = '<span class="au-tag ' + g.bucket + '">' + reviewLabels[g.bucket] + '</span>';
  const files = multi
    ? '<button class="au-more" data-expand="' +
      g.index +
      '" aria-expanded="' +
      open +
      '">' +
      (ready && !hold ? '已选 ' + n(count) + ' / ' : '') +
      n(g.items.length) +
      ' 项' +
      (count && count !== g.items.length ? ' · 已选 ' + size(total(selected)) : '') +
      ico('down') +
      '</button>'
    : '';
  const icon = rowsByID.get(r.itemID)?.icon;
  const glyph =
    r.kind === 'artifact'
      ? r.tag === '压缩包'
        ? 'archive'
        : 'package'
      : r.kind === 'temp'
        ? 'folder'
        : icon && /^[a-z0-9-]+$/.test(icon)
          ? icon
          : tree
            ? 'git'
            : volume
              ? 'docker'
              : icons[r.kind] || 'folder';
  const contents = [r.purpose, why, r.impact].filter((s, i, a) => s && s !== g.name && a.indexOf(s) === i);
  const detail =
    multi && open
      ? '<div class="au-files">' +
        g.items
          .map(
            (file, i) =>
              '<div>' +
              selector(g, options, i) +
              '<div><bdi>' +
              esc(file.name) +
              '</bdi>' +
              pathText(file.path) +
              (!uniqueReason ? '<small>' + esc(file.reason) + '</small>' : '') +
              (commonAI ? '' : aiText(file)) +
              '</div><span>' +
              size(file.private) +
              '<small>' +
              when(file) +
              '</small></span></div>'
          )
          .join('') +
        '</div>'
      : '';
  return (
    '<article class="au-group ' +
    (count ? 'au-picked' : '') +
    '"><div class="au-line">' +
    selector(g, options) +
    appIcon(glyph) +
    '<div class="au-core"><div class="au-title"><strong>' +
    esc(g.name) +
    '</strong>' +
    tag +
    (g.owner ? '<span class="au-origin" title="' + esc(g.owner) + '">' + esc(g.owner) + '</span>' : '') +
    files +
    '</div>' +
    (multi && g.path ? '<div class="au-parent">所在位置 ' + pathText(g.path) + '</div>' : pathText(g.path)) +
    (contents.length ? '<div class="au-reason">' + contents.map(esc).join(' · ') + '</div>' : '') +
    (commonAI ? aiText(r) : '<span class="au-ai">展开查看逐项分析</span>') +
    '</div>' +
    '<div class="au-amount"><b>' +
    size(hold || volume ? g.allocated : g.bytes) +
    '</b><span>' +
    (volume ? '引擎统计' : hold ? '占用 · 不计入' : '独占 · 共 ' + size(g.allocated)) +
    '</span><span>' +
    when(g) +
    '</span>' +
    forceButton +
    (canInspect(g, ready, locked)
      ? '<button class="au-more" data-inspect-index="' + g.index + '">查看详情' + ico('next') + '</button>'
      : '') +
    '</div></div>' +
    detail +
    '</article>'
  );
}

export { canInspect, collect, groupHTML, kinds, n, rank, reviewLabels, total };
