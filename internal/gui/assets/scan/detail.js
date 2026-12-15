import { previewArtifacts } from '../cleanup/artifacts.js';
import { previewForced } from '../cleanup/force.js';
import { previewManual } from '../cleanup/manual.js';
import { previewTree } from '../cleanup/worktree.js';
import { api } from '../core/api.js';
import { $, closeDialog, modal, show, toast } from '../core/dom.js';
import { esc, size, when } from '../core/format.js';
import { appIcon, ico } from '../core/icons.js';
import { operation, page, rowsByID, selected, switchPage, targetAt } from '../core/session.js';
import {
  activityNote,
  canForce,
  canMove,
  hasArtifacts,
  ignoredTree,
  manualItem,
  readyTree,
  summary,
  validAI
} from '../core/targets.js';
import { providers, settings } from '../pages/providers.js';
import { toggle } from './list.js';
import { aiLabel, badge, contextPanel, summaryPanel, unlockAdvice } from './summary.js';

function openTarget(path) {
  const item = targetAt(path);
  if (item) detail(item.id);
  else toast('目标已变化，请重新扫描');
}

// Return paths belong to the caller. Individual dialogs never import the
// detail view, so the same previews can also open from grouped results.

function manualCheck(item, report) {
  return previewManual(item, report, () => detail(item.id, report));
}

function treePreview(item) {
  return previewTree(item, () => detail(item.id));
}

function artifactPreview(item) {
  return previewArtifacts(item, () => detail(item.id));
}

function detail(id, report = null, review = null) {
  if (review) {
    const snapshot = rowsByID.get(id);
    if (!snapshot || review.itemID !== id || review.kind !== 'protected') return;
    report = {
      ...snapshot,
      reason: review.reason || snapshot.reason,
      ai: review.ai || '',
      provider: review.provider || 'rules',
      method: review.ai ? 'generated' : 'rules'
    };
  }
  const item = report || rowsByID.get(id);
  if (!item) return;
  const engine = item.group === 'docker' && !item.path.endsWith('/data.img');
  const actions = engine ? [['关闭', closeDialog]] : [['访达定位', () => api('/api/reveal', { id }), 'mini', 'folder']];
  if (item.group !== 'docker' && page !== 'map')
    actions.push([
      '空间地图',
      () => {
        closeDialog();
        switchPage('map', item.path);
      },
      'mini',
      'map'
    ]);
  if (canMove(item))
    actions.push([
      selected.has(id) ? '取消选择' : '加入清单',
      () => {
        toggle(id);
        closeDialog();
      },
      'gold',
      'check'
    ]);
  if (ignoredTree(item)) actions.push(['查看忽略项', () => treePreview(item), 'mini', 'git']);
  if (readyTree(item)) actions.push(['核对整树', () => treePreview(item), hasArtifacts(item) ? 'mini' : 'gold', 'git']);
  if (hasArtifacts(item)) actions.push(['整理产物', () => artifactPreview(item), 'gold', 'package']);
  if (manualItem(item)) actions.push(['手动移除', () => manualCheck(item, report), 'mini manualAction', 'trash']);
  if (!review && canForce(item)) actions.push(['强制删除', () => previewForced([item]), 'mini forceButton', 'trash']);
  if (review) {
    actions.splice(0, actions.length, ['返回审核', closeDialog]);
    if (canForce(item)) actions.push(['强制删除', () => previewForced([item]), 'mini forceButton', 'trash']);
    if (!engine)
      actions.push([
        '在扫描明细中核对',
        () => {
          closeDialog();
          switchPage('home');
          detail(id);
        },
        'mini',
        'disk'
      ]);
  }
  const treeStatus =
    item.group === 'worktree'
      ? '<section class="treeStatus"><div>' +
        badge(item) +
        '<strong>' +
        (readyTree(item) ? '可单独核对整棵工作树' : ignoredTree(item) ? '须先检查 Git 忽略项' : '建议保留，可手动强制删除') +
        '</strong></div>' +
        (item.active ? '<p class="confirmtext">' + esc(activityNote(item)) + '</p>' : '') +
        '<p>' +
        esc(item.reason || '请重新扫描确认当前 Git 状态。') +
        '</p>' +
        (hasArtifacts(item)
          ? '<p class="fileHint">可单独整理 ' +
            item.artifactCount +
            ' 个产物，独占 ' +
            size(item.artifactBytes) +
            '。仅核对 .local 中的候选文件。</p>'
          : item.active && item.artifactCount
            ? '<p class="fileHint">.local 下有 ' +
              item.artifactCount +
              ' 个文件符合大小和时间条件，独占 ' +
              size(item.artifactBytes) +
              '。当前受保护，未计入可整理产物。</p>'
            : '') +
        '</section>'
      : '';
  const value = (label, value) => '<div><span>' + label + '</span><b>' + esc(value) + '</b></div>';
  const note = report
    ? '<div class="ai reportEvidence"><div class="aihead">' +
      ico(validAI(item) ? 'spark' : 'info') +
      esc(aiLabel(item)) +
      '<span class="spacer"></span><button class="mini" id="ask">AI 服务设置</button></div>' +
      '<p id="opinion">' +
      esc(item.ai || summary(item)) +
      '</p><p class="reportNote">' +
      (validAI(item) ? '基于去标识的用途、文件类型和状态分析，权限由本机核对。' : '当前显示本机规则说明。') +
      '</p></div>'
    : summaryPanel(item, true);
  show(
    review ? '仅分析 · 不计入清单' : report ? '分析结果' : '项目详情',
    '<div class="rowtop">' +
      appIcon(item.icon) +
      '<strong>' +
      esc(item.name) +
      '</strong><span class="spacer"></span>' +
      '<button class="analyzeButton" id="analyzeTarget" title="启用 API 后发送去标识信息">' +
      ico('spark') +
      (report ? ' 重新分析' : ' AI 分析') +
      '</button></div><div class="path">' +
      (engine ? '容器引擎内部资源 · 用量与宿主磁盘不可相加' : esc(item.path)) +
      '</div>' +
      '<div class="summary">' +
      value(engine ? '引擎统计' : '目录占用', size(item.size)) +
      value('独占空间', engine ? '未测量' : size(item.private)) +
      value('最近修改', when(item)) +
      '</div>' +
      (report ? note + treeStatus : treeStatus + note) +
      (item.warning ? '<p class="confirmtext">' + esc(item.warning) + '</p>' : '') +
      (item.active
        ? '<div class="unlockInfo"><strong>如何重新核对</strong><p>' + esc(unlockAdvice(item)) + '</p></div>'
        : '') +
      (manualItem(item)
        ? '<p class="manualNote">仅允许单项核对。手动移除会将整个目录移至废纸篓，不加入批量清单。</p>'
        : '') +
      (report && item.files ? '<p>本机检查了 ' + Number(item.files).toLocaleString('zh-CN') + ' 个文件。</p>' : '') +
      contextPanel(item) +
      (treeStatus
        ? ''
        : badge(item) +
          (item.active ? '<p class="confirmtext">' + esc(activityNote(item)) + '</p>' : '') +
          (item.reason ? '<p>' + esc(item.reason) + '</p>' : '')) +
      (item.unknown ? '<p>其中 ' + size(item.unknown) + ' 无法确定独占量，未计入预计释放。</p>' : ''),
    actions
  );
  if (report || actions.length > 3 || manualItem(item)) modal.classList.add('wide');
  $('analyzeTarget').onclick = () => analyzeTarget(item);
  $('ask').onclick = () => settings(() => detail(id, report, review));
}

async function analyzeTarget(item) {
  if (operation) return;
  const { id, path } = item;
  const payload = providers.payload();
  if (!payload)
    return settings(() => {
      if (rowsByID.has(id)) detail(id);
    });
  show(
    '正在请求 ' + providers.label(),
    '<div class="localCheck" role="status">' +
      ico('spark') +
      '<strong>' +
      esc(item.name) +
      '</strong></div>' +
      '<p>仅发送去标识的用途、类型、时间与容量区间、状态等信息。不会删除文件。</p>',
    [['关闭', closeDialog]]
  );
  const marker = $('modalBody').firstElementChild;
  try {
    const data = await api('/api/analyze', { id, ...payload });
    // A closed or replaced dialog belongs to another interaction. Do not
    // overwrite it, and never merge a previous cloud summary into this report.
    if (!modal.open || !marker.isConnected) return;
    const current = rowsByID.get(id);
    if (!current || current.path !== path) throw Error('目录已变化，请重新扫描。');
    detail(id, {
      ...current,
      ...data,
      id,
      path,
      manualAllowed: current.manualAllowed,
      ai: data.ai || '',
      provider: data.provider || 'rules',
      method: data.method || 'rules',
      active: data.active || current.active,
      parts: data.parts || []
    });
  } catch (error) {
    if (modal.open && marker.isConnected)
      show('未完成分析', '<p>' + esc(error.message) + '</p>', [
        ['关闭', closeDialog],
        ['返回详情', () => detail(id)],
        ['重新分析', () => analyzeTarget(item), 'gold', 'spark']
      ]);
  }
}

export { analyzeTarget, artifactPreview, detail, manualCheck, openTarget, treePreview };
