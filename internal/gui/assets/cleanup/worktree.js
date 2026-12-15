import { previewArtifacts } from './artifacts.js';
import { api } from '../core/api.js';
import { $, closeDialog, feedback, show } from '../core/dom.js';
import { esc, size } from '../core/format.js';
import { operation, refresh, rowsByID, setOperation, unavailable } from '../core/session.js';
import { hasArtifacts, ignoredTree, readyTree } from '../core/targets.js';
import { selection } from '../scan/list.js';
import { localFacts, summaryPanel } from '../scan/summary.js';

async function previewTree(item, back) {
  const current = rowsByID.get(item.id);
  if (unavailable()) return feedback('请等待当前任务结束');
  if (!current || current.path !== item.path || (!readyTree(current) && !ignoredTree(current)))
    return feedback('工作树状态已变化，请重新查看详情');
  item = current;
  setOperation(true);
  show('正在核对工作树', '<p>正在确认登记、提交、分支合并情况和被忽略的本地项目。</p>');
  $('closeModal').disabled = true;
  let preview;
  try {
    preview = await api('/api/tree/check', { id: item.id });
  } catch (error) {
    show('暂时保留这棵工作树', '<p>' + esc(error.message) + '</p>', [['返回详情', back, 'gold']]);
    return;
  } finally {
    setOperation(false);
    $('closeModal').disabled = false;
  }
  const code = (preview.head || '').slice(0, 8);
  const list = (preview.ignored || []).map(path => '<div>' + esc(path) + '</div>').join('');
  const actions = [
    ['返回详情', back],
    ['访达定位', () => api('/api/reveal', { id: item.id }), 'mini', 'folder']
  ];
  const body =
    '<div class="path">' +
    esc(item.path) +
    '</div><p>分支　' +
    esc(item.branch) +
    '　·　提交 ' +
    esc(code) +
    '</p>' +
    summaryPanel(rowsByID.get(item.id) || item) +
    localFacts(item) +
    '<h3>Git 忽略项 · ' +
    preview.count +
    '</h3>' +
    (list ? '<div class="path">' + list + '</div>' : '<p>未发现被忽略的文件。</p>');
  if (!readyTree(item) || !preview.movable || !preview.ticket) {
    if (hasArtifacts(item)) actions.push(['整理产物', () => previewArtifacts(item, back), 'gold', 'package']);
    show(
      '建议保留工作树',
      body + '<p class="confirmtext">当前不移动整棵工作树。' + esc(item.reason || '请先在访达中核对 Git 忽略项。') + '</p>',
      actions
    );
    return;
  }
  actions.push([
    '移至废纸篓',
    async () => {
      if (operation || !$('consent')?.checked) return;
      if (unavailable() || !readyTree(rowsByID.get(item.id)) || rowsByID.get(item.id).path !== item.path)
        return feedback('工作树状态已变化，请重新核对');
      setOperation(true);
      $('closeModal').disabled = true;
      show('正在重新验证 Git 状态', '<p>状态发生变化时将停止移动。</p>');
      try {
        await api('/api/tree/move', { id: item.id, path: item.path, confirm: preview.ticket });
        await refresh();
        show('工作树已移至废纸篓', '<p>分支已保留。请在清空废纸篓前通过清理记录恢复，避免工作树登记失效。</p>', [
          ['完成', closeDialog, 'gold']
        ]);
      } catch (error) {
        show('未完成工作树整理', '<p>' + esc(error.message) + '</p>', [['返回', closeDialog, 'gold']]);
      } finally {
        setOperation(false);
        $('closeModal').disabled = false;
        selection();
      }
    },
    'gold',
    'trash'
  ]);
  show(
    '单独处理此工作树',
    body +
      '<p>将通过 Git 把整棵工作树移到本机废纸篓，保留分支。预计独占 ' +
      size(item.private) +
      '。在清空废纸篓前，可以从清理记录尝试恢复。</p><label class="agree"><input id="consent" type="checkbox">我已核对上述路径与忽略项，确认没有正在使用的工作。</label>',
    actions
  );
  const submit = $('modalFoot').lastElementChild;
  submit.disabled = true;
  $('consent').onchange = event => (submit.disabled = !event.target.checked);
}

export { previewTree };
