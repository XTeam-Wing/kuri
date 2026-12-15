import { $, render, setText } from '../core/dom.js';
import { dateTime, esc, size } from '../core/format.js';
import { ico } from '../core/icons.js';
import { cloudBusy, rowsByID, state } from '../core/session.js';
import { activityNote, localUse, projectItem, readyTree, summary, validAI } from '../core/targets.js';
import { providers } from '../pages/providers.js';

const textRisk = { low: '低风险', review: '建议复核', keep: '建议保留' };

const analysisStatus = () => (cloudBusy() ? providers.label(state.model) + ' 正在总结' : '');

function badge(item) {
  if (item.active) return '<span class="badge keep" title="' + esc(activityNote(item)) + '">活跃会话</span>';
  if (item.group === 'worktree')
    return readyTree(item) ? '<span class="badge review">可核对</span>' : '<span class="badge keep">建议保留</span>';
  const title = textRisk[item.risk];
  return '<span class="badge ' + item.risk + '">' + title + '</span>';
}

function treeName(item) {
  const name = item.path.split('/').at(-2) || '';
  return item.origin === 'Codex' ? 'Codex · ' + name : item.origin || 'Git';
}

function aiLabel(item) {
  return validAI(item) ? providers.label(item.provider) + ' · AI 摘要' : '本机规则';
}

function summaryPanel(item, review = false) {
  return (
    '<div class="ai" data-live="' +
    esc(item.id) +
    '"><div class="aihead">' +
    ico('spark') +
    '<span data-label>' +
    esc(aiLabel(item)) +
    '</span>' +
    (review ? '<span class="spacer"></span><button class="mini" id="ask">AI 服务设置</button>' : '') +
    '</div><p data-summary' +
    (review ? ' id="opinion"' : '') +
    '>' +
    esc(summary(item)) +
    '</p></div>'
  );
}

function localFacts(item) {
  const { purpose, source, marker } = localUse(item);
  const project = item.project && projectItem(item) ? item.project + ' · ' : '';
  return (
    '<div class="localFacts">' +
    (item.owner ? '<div><b>来源项目</b>' + esc(item.owner) + '</div>' : '') +
    '<div><b>本机用途</b>' +
    (marker ? '<em class="guess">' + marker + '</em>' : '') +
    esc(project + purpose) +
    '</div>' +
    '<div><b>判断依据</b>' +
    esc(source) +
    '</div>' +
    (item.impact ? '<div><b>清理影响</b>' + esc(item.impact) + '</div>' : '') +
    '</div>'
  );
}

function coverage() {
  const nonempty = state.items.filter(item => item.size > 0);
  const count = nonempty.filter(validAI).length;
  const mode = providers.configured() ? '已启用 ' + providers.label() : '未启用 API · 使用基础规则';
  return (
    '<div class="aihead">' +
    ico('spark') +
    esc(mode) +
    '</div>' +
    '<p>' +
    count +
    ' 项已有 API 摘要缓存，' +
    (nonempty.length - count) +
    ' 项使用规则说明。自动清理在启用自动分析后调用 API。</p>' +
    (state.analyzing ? '<p>' + esc(analysisStatus()) + '</p>' : '') +
    (state.cloudError && !cloudBusy() ? '<p class="confirmtext">' + esc(state.cloudError) + '</p>' : '')
  );
}
// Update only the live text. A cloud review, keyboard focus, active selection
// and consent checkbox must survive changes in other summaries.

function syncDialog() {
  const body = $('modalBody');
  if (!body.querySelector('[data-live],#coverage')) return;
  const scroll = body.scrollTop;
  const live = body.querySelectorAll('[data-live]');
  let count = 0;
  for (const block of live) {
    const item = rowsByID.get(block.dataset.live);
    if (!item) continue;
    setText(block.querySelector('[data-label]'), aiLabel(item));
    setText(block.querySelector('[data-summary]'), summary(item));
    if (validAI(item)) count++;
  }
  setText($('planCoverage'), count ? 'AI 已总结 ' + count + ' 项' : '基础规则');
  if ($('coverage')) render('coverage', coverage());

  if (body.scrollTop !== scroll) body.scrollTop = scroll;
}

function contextPanel(item) {
  const info = item.context || {};
  const pieces = (item.parts || []).filter(it => it.size);
  const changes = (item.changed || 0) + (item.untracked || 0);
  const delta = Math.floor(Date.now() / 1000) - info.lastActive;
  const recent = info.lastActive > 0 && delta >= 0 && delta < 72 * 3600;
  const timestamp =
    info.lastActive > 0 ? '最近活动 ' + dateTime(info.lastActive) + (recent ? '（近 72 小时）' : '') : '最近活动时间未知';
  const session =
    info.threads > 0
      ? '已关联 ' + info.threads + ' 个 Codex 会话，' + timestamp + (info.pinned ? ' · 有置顶会话' : '')
      : '未关联到 Codex 会话，不能据此判断是否闲置。';
  return (
    '<div class="contextText">' +
    localFacts(item) +
    (item.branch ? '<p>分支　' + esc(item.branch) + (info.commit ? '　·　' + esc(info.commit) : '') + '</p>' : '') +
    (projectItem(item) && item.size ? '<p>' + esc(session) + '</p>' : '') +
    (changes
      ? '<p class="confirmtext">已修改 ' + (item.changed || 0) + ' 项　·　未跟踪 ' + (item.untracked || 0) + ' 项</p>'
      : '') +
    (pieces.length
      ? '<h3>主要内容</h3>' +
        pieces
          .map(
            piece =>
              '<div class="piece"><span>' +
              esc(piece.name) +
              '</span><span>' +
              size(piece.size) +
              '</span><span>独占 ' +
              size(piece.private) +
              '</span></div>'
          )
          .join('')
      : '') +
    '</div>'
  );
}

function unlockAdvice(item) {
  const reason = String(item.active);
  if (reason.includes('置顶')) return '先确认关联会话不再使用此目录，取消置顶后重新扫描。';
  if (reason.includes('会话')) return '相关会话结束后，等待最近活动超过 72 小时再重新扫描。';
  return '检查关联会话。需要移除时可在扫描明细中勾选并强制删除。';
}

export {
  aiLabel,
  analysisStatus,
  badge,
  contextPanel,
  coverage,
  localFacts,
  summaryPanel,
  syncDialog,
  treeName,
  unlockAdvice
};
