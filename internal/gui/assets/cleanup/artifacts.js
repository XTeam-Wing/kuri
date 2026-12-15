import { api } from '../core/api.js';
import { $, closeDialog, feedback, modal, setText, show } from '../core/dom.js';
import { dateTime, esc, size, sum } from '../core/format.js';
import { ico } from '../core/icons.js';
import { operation, refresh, rowsByID, setOperation, switchPage, unavailable } from '../core/session.js';
import { hasArtifacts, labels, localUse } from '../core/targets.js';
import { summaryPanel } from '../scan/summary.js';

// Artifact tickets and selections stay inside this dialog. They never enter
// the ordinary cleanup set, or the separate whole-worktree confirmation.

async function previewArtifacts(item, back) {
  if (unavailable()) return feedback('请等待当前任务结束');
  const current = rowsByID.get(item.id);
  if (!hasArtifacts(current) || current.path !== item.path) return feedback('产物状态已变化，请重新扫描');
  setOperation(true);
  show('正在核对本地产物', '<p>正在检查文件状态和独占空间，不读取文件内容。</p>');
  $('closeModal').disabled = true;
  let preview;
  try {
    preview = await api('/api/artifacts/check', { id: item.id });
    const files = preview.files || [];
    if (!files.length) throw Error('目前没有可单独整理的文件。请重新扫描查看最新结果。');
    const ids = new Set();
    for (const file of files) {
      if (
        !file.id ||
        ids.has(file.id) ||
        !file.relative?.startsWith('.local/') ||
        file.relative.split('/').some(part => !part || part === '.' || part === '..')
      )
        throw Error('核对清单无效，请重新检查工作树。');
      ids.add(file.id);
    }
    if (!preview.ticket) throw Error('未取得本次核对凭据，请重试。');
  } catch (error) {
    show('暂时保留本地产物', '<p>' + esc(error.message) + '</p>', [
      ['关闭', closeDialog],
      ['返回详情', back, 'gold']
    ]);
    return;
  } finally {
    setOperation(false);
    $('closeModal').disabled = false;
  }
  const files = preview.files.sort((a, b) => b.private - a.private || a.relative.localeCompare(b.relative));
  const choices = new Set(),
    kinds = new Map();
  files.forEach((file, index) => {
    if (!kinds.has(file.kind)) kinds.set(file.kind, []);
    kinds.get(file.kind).push(index);
  });
  const categories = [...kinds];
  const total = sum(files, 'private');
  const valid = () => {
    const latest = rowsByID.get(item.id);
    return !unavailable() && hasArtifacts(latest) && latest.path === item.path;
  };
  function fileRow(index, confirming) {
    const file = files[index];
    const title = esc(file.relative);
    const body =
      '<span class="artifactText"><bdi>' +
      title +
      '</bdi><small>' +
      esc(file.kind) +
      '　·　' +
      (file.modified ? '修改于 ' + dateTime(file.modified) : '修改时间未知') +
      '　·　占用 ' +
      size(file.size) +
      '</small>' +
      '<span>' +
      esc(file.reason) +
      '</span></span><strong>独占 ' +
      size(file.private) +
      '</strong>';
    return (
      '<div class="artifactRow">' +
      (confirming
        ? '<div class="fileLine">' + body + '</div>'
        : '<label class="fileLine"><input type="checkbox" data-artifact="' +
          index +
          '" ' +
          (choices.has(file.id) ? 'checked' : '') +
          '>' +
          body +
          '</label>') +
      '<button class="mini revealArtifact" data-reveal-file="' +
      index +
      '" aria-label="访达定位 ' +
      title +
      '" title="访达定位">' +
      ico('folder') +
      '</button></div>'
    );
  }
  function locateFiles() {
    $('artifactFiles').onclick = async event => {
      const button = event.target.closest('[data-reveal-file]');
      if (!button) return;
      const file = files[Number(button.dataset.revealFile)];
      button.disabled = true;
      try {
        await api('/api/reveal', { path: item.path + '/' + file.relative });
      } catch (error) {
        if (button.isConnected) feedback(error.message);
      } finally {
        button.disabled = false;
      }
    };
  }
  function heading() {
    const latest = rowsByID.get(item.id) || item;
    const { source, marker } = localUse(latest);
    return (
      '<div class="artifactHead"><strong>' +
      (marker ? '<em class="guess">' + marker + '</em>' : '') +
      esc(labels(latest)) +
      '</strong><div class="path">' +
      esc(item.path) +
      '</div></div>' +
      summaryPanel(latest) +
      '<p class="artifactSource">工作树用途依据　' +
      esc(source) +
      '　·　文件类别与影响来自本机规则</p>'
    );
  }
  function choose() {
    const groups = categories
      .map(
        ([kind, indexes], i) =>
          '<section class="artifactGroup"><label class="artifactGroupHead"><input type="checkbox" data-kind="' +
          i +
          '" aria-label="选择或取消全部' +
          esc(kind) +
          '">' +
          '<strong>' +
          esc(kind) +
          '</strong><span>' +
          indexes.length +
          ' 个文件</span><span class="spacer"></span><span>独占 ' +
          size(indexes.reduce((n, index) => n + files[index].private, 0)) +
          '</span></label>' +
          indexes.map(index => fileRow(index, false)).join('') +
          '</section>'
      )
      .join('');
    show(
      '整理产物 · ' + files.length + ' 个文件',
      heading() +
        '<p>仅在此工作树的 .local 中选取文件，保留源码和目录。按类别勾选前，请核对下方文件与影响。</p>' +
        (categories.length > 1
          ? '<div class="jumpKinds">' +
            categories
              .map(
                ([kind, indexes], i) => '<button data-jump="' + i + '">' + esc(kind) + ' · ' + indexes.length + '</button>'
              )
              .join('') +
            '</div>'
          : '') +
        '<div id="artifactFiles">' +
        groups +
        '</div>',
      [
        ['取消', closeDialog],
        ['下一步', confirmSelection, 'gold']
      ]
    );
    modal.classList.add('artifactModal');
    const counter = document.createElement('div');
    counter.className = 'artifactCount';
    counter.setAttribute('aria-live', 'polite');
    $('modalFoot').prepend(counter);
    const next = $('modalFoot').lastElementChild;
    const box = $('artifactFiles'),
      members = box.querySelectorAll('[data-artifact]');
    $('modalBody')
      .querySelectorAll('[data-jump]')
      .forEach(button => {
        button.onclick = () =>
          box.querySelectorAll('.artifactGroup')[Number(button.dataset.jump)].scrollIntoView({ block: 'start' });
      });
    function recompute() {
      const bytes = files.reduce((n, file) => n + (choices.has(file.id) ? file.private : 0), 0);
      for (const check of box.querySelectorAll('[data-kind]')) {
        const indexes = categories[Number(check.dataset.kind)][1];
        const count = indexes.filter(index => choices.has(files[index].id)).length;
        check.checked = count === indexes.length;
        check.indeterminate = count > 0 && !check.checked;
      }
      counter.innerHTML =
        '已选 <b>' +
        choices.size +
        '</b> 个，独占 <b>' +
        size(bytes) +
        '</b><small>未选 ' +
        (files.length - choices.size) +
        ' 个，独占 ' +
        size(total - bytes) +
        '</small>';
      next.disabled = !choices.size;
    }
    box.onchange = event => {
      const target = event.target;
      if (!target.matches('[data-kind],[data-artifact]')) return;
      const indexes = target.hasAttribute('data-kind')
        ? categories[Number(target.dataset.kind)][1]
        : [Number(target.dataset.artifact)];
      for (const index of indexes) {
        if (target.checked) choices.add(files[index].id);
        else choices.delete(files[index].id);
      }
      if (target.hasAttribute('data-kind'))
        for (const check of members) check.checked = choices.has(files[Number(check.dataset.artifact)].id);
      recompute();
    };
    locateFiles();
    recompute();
  }
  function confirmSelection() {
    if (!choices.size) return;
    if (!valid()) return feedback('工作树状态已变化或正在扫描，请稍后重新核对。');
    const indexes = files.map((_, index) => index).filter(index => choices.has(files[index].id));
    const chosen = indexes.map(index => files[index]);
    const ids = chosen.map(file => file.id);
    show(
      '确认移走 ' + ids.length + ' 个产物 · 独占 ' + size(sum(chosen, 'private')),
      heading() +
        '<p class="confirmtext">下列文件将移到废纸篓。日志、测试结果或压缩包可能是唯一副本，清空废纸篓后无法通过栗子恢复。请逐项核对。</p>' +
        '<div id="artifactFiles">' +
        indexes.map(index => fileRow(index, true)).join('') +
        '</div>' +
        '<label class="agree fileConsent"><input type="checkbox" id="fileConsent">我已确认不再需要这些文件</label>',
      [
        ['返回选择', choose],
        ['移至废纸篓', () => move(ids), 'gold', 'trash']
      ]
    );
    modal.classList.add('artifactModal');
    locateFiles();
    const submit = $('modalFoot').lastElementChild;
    submit.disabled = true;
    $('fileConsent').onchange = event => (submit.disabled = !event.target.checked);
  }
  async function move(ids) {
    if (operation || !$('fileConsent')?.checked) return;
    if (!valid()) return feedback('工作树状态已变化或正在扫描，请稍后重新核对。');
    setOperation(true);
    $('closeModal').disabled = true;
    const token = { confirm: preview.ticket };
    show(
      '正在逐项核对产物',
      '<progress id="fileProgress" value="0" max="' +
        ids.length +
        '"></progress><p id="fileStatus" role="status">已核对 0 / ' +
        ids.length +
        ' 项</p><p>会重新核对文件和 Git 状态。未选择的文件和工作树目录保持原位。</p>',
      [
        [
          '完成当前项后停止',
          async () => {
            await api('/api/artifacts/stop', token);
            stop.disabled = true;
            stop.textContent = '正在停止…';
          }
        ]
      ]
    );
    const bar = $('fileProgress'),
      status = $('fileStatus'),
      stop = $('modalFoot').lastElementChild;
    let nextPoll,
      done = false;
    async function progress() {
      try {
        const p = await api('/api/artifacts/status', token);
        bar.value = p.checked;
        setText(status, '已核对 ' + p.checked + ' / ' + ids.length + ' 项　·　已移至废纸篓 ' + p.moved + ' 个文件');
      } catch {}
      if (!done) nextPoll = setTimeout(progress, 700);
    }
    nextPoll = setTimeout(progress, 400);
    try {
      const result = await api('/api/artifacts/move', { id: item.id, ids, confirm: preview.ticket, path: item.path });

      const failed = result.failed || [];
      const remaining = ids.length - result.moved;
      const title = '已移至废纸篓 ' + result.moved + ' 个文件' + (remaining ? ' · ' + remaining + ' 个未完成' : '');
      show(
        title,
        (result.moved ? '<p>工作树已保留。清空废纸篓前，可以从清理记录尝试恢复文件。</p>' : '') +
          failed.map(message => '<p class="confirmtext">' + esc(message) + '</p>').join(''),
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
    } catch (error) {
      show('未能确认产物整理结果', '<p>' + esc(error.message) + '</p><p>请先核对清理记录和原目录，再重新扫描。</p>', [
        [
          '清理记录',
          () => {
            closeDialog();
            switchPage('log');
          }
        ],
        ['关闭', closeDialog, 'gold']
      ]);
    } finally {
      done = true;
      clearTimeout(nextPoll);
      setOperation(false);
      $('closeModal').disabled = false;
      await refresh();
    }
  }
  choose();
}

export { previewArtifacts };
