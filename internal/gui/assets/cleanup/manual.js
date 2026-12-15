import { api } from '../core/api.js';
import { $, closeDialog, feedback, modal, setText, show } from '../core/dom.js';
import { dateTime, esc, size } from '../core/format.js';
import { appIcon, ico } from '../core/icons.js';
import { operation, refresh, rowsByID, setOperation, switchPage, unavailable } from '../core/session.js';
import { manualItem, validAI } from '../core/targets.js';
import { aiLabel, badge, unlockAdvice } from '../scan/summary.js';

async function previewManual(item, report, back) {
  const { id, path } = item;
  const current = () => manualItem(rowsByID.get(id)) && rowsByID.get(id).path === path;
  if (unavailable()) return feedback('请等待当前扫描或整理结束。');
  if (!current()) return feedback('此项目已受保护或发生变化，请重新扫描。');
  setOperation(true);
  $('closeModal').disabled = true;
  show('核对整个目录', '<p>正在核对目录和文件身份，尚未移动任何文件。</p>');
  let preview;
  try {
    preview = await api('/api/manual/check', { id });
    if (
      !current() ||
      !preview?.ticket ||
      preview.id !== id ||
      preview.path !== path ||
      !preview.basename ||
      preview.basename !== path.split('/').at(-1)
    )
      throw Error('目录信息不一致，请重新扫描并核对。');
  } catch (error) {
    show('暂时无法移除', '<p>' + esc(error.message) + '</p><p>' + esc(unlockAdvice(item)) + '</p>', [
      ['关闭', closeDialog],
      ['返回查看', back, 'gold']
    ]);
    return;
  } finally {
    setOperation(false);
    $('closeModal').disabled = false;
  }
  if (!preview.models?.length) return manualConfirm(item, report, preview, back);
  const choose = () => {
    const options = [...preview.models, preview];
    show(
      '选择要移除的模型',
      '<div class="path">' +
        esc(path) +
        '</div>' +
        '<p>可单独移走一个模型的全部版本。请选择范围，下一步再确认目录名。</p>' +
        '<div class="modelOptions">' +
        options
          .map((p, n) => {
            const all = p === preview;
            const note = all ? '包括全部模型和其他文件' : '请确认其他任务不再依赖此模型';
            return (
              '<button data-model="' +
              n +
              '" class="' +
              (all ? 'allModels' : '') +
              '">' +
              appIcon(item.icon) +
              '<span><b>' +
              esc(all ? '移除整个模型库' : p.basename) +
              '</b><small>' +
              note +
              '</small></span>' +
              '<span>独占 ' +
              size(p.private) +
              '</span>' +
              ico('next') +
              '</button>'
            );
          })
          .join('') +
        '</div>',
      [
        ['返回查看', back],
        ['访达定位', () => api('/api/reveal', { id }), 'mini', 'folder']
      ]
    );
    modal.classList.add('wide');
    for (const b of modal.querySelectorAll('[data-model]')) {
      b.onclick = () => manualConfirm(item, report, options[Number(b.dataset.model)], choose);
    }
  };
  choose();
}

function manualConfirm(item, report, preview, back) {
  const { id, path, basename } = preview;
  const singleModel = path !== item.path;
  const current = () => manualItem(rowsByID.get(id)) && rowsByID.get(id).path === item.path;
  const basis = report || rowsByID.get(id);
  const evidence = basis.ai || basis.reason || basis.impact;
  const description = validAI(basis) ? aiLabel(basis) : '本机规则';
  const facts = [
    ['目录占用', size(preview.size)],
    ['独占空间', size(preview.private)],
    ['目录内文件', Number(preview.files).toLocaleString('zh-CN')],
    ['最近修改', preview.modified ? dateTime(preview.modified) : '—']
  ];
  const warning = preview.warning || '目录可能含有唯一副本。请确认已有备份，且所有依赖它的应用都已退出。';
  show(
    singleModel ? '手动移除单个模型' : '手动移除整个目录',
    '<div class="rowtop">' +
      appIcon(item.icon) +
      '<strong>' +
      esc(preview.name) +
      '</strong>' +
      badge(item) +
      '</div>' +
      '<div class="path manualPath"><bdi>' +
      esc(path) +
      '</bdi></div>' +
      '<div class="summary manualStats">' +
      facts.map(([label, value]) => '<div><span>' + label + '</span><b>' + esc(value) + '</b></div>').join('') +
      '</div>' +
      (singleModel
        ? ''
        : '<div class="ai"><div class="aihead">' +
          ico(validAI(basis) ? 'spark' : 'info') +
          esc(description) +
          '</div><p>' +
          esc(evidence) +
          '</p></div>') +
      '<div class="manualRisk"><strong>' +
      (singleModel ? '仅将此模型目录移至废纸篓' : '将整个目录及其全部内容移至废纸篓') +
      '</strong>' +
      '<p>' +
      esc(singleModel ? preview.impact : report?.impact || preview.impact || item.impact) +
      '</p><p>' +
      esc(warning) +
      '</p>' +
      '<p>清空废纸篓后，无法通过栗子恢复。</p></div>' +
      '<label class="manualLabel" for="manualName">请输入完整目录名 <bdi>' +
      esc(basename) +
      '</bdi> 确认</label>' +
      '<input id="manualName" type="text" autocomplete="off" autocorrect="off" autocapitalize="none" spellcheck="false" aria-describedby="manualTip">' +
      '<small id="manualTip" role="status">需完全一致，区分大小写和空格。</small>',
    [
      ['返回查看', back],
      ['访达定位', () => api('/api/reveal', { path }), 'mini', 'folder'],
      ['移至废纸篓', move, 'gold', 'trash']
    ]
  );
  modal.classList.add('wide');
  const submit = $('modalFoot').lastElementChild,
    field = $('manualName');
  submit.disabled = true;
  function compare() {
    const match = field.value === basename;
    submit.disabled = !match;
    field.setAttribute('aria-invalid', !!field.value && !match);
    setText(
      $('manualTip'),
      match
        ? '目录名一致。点击后会再次核对目录状态。'
        : field.value
          ? '目录名不一致，请检查大小写和空格。'
          : '需完全一致，区分大小写和空格。'
    );
  }
  field.oninput = e => {
    if (e.isComposing) {
      submit.disabled = true;
      return;
    }
    compare();
  };
  field.oncompositionend = compare;
  async function move() {
    if (operation || submit.disabled || !field.isConnected || field.value !== basename) return;
    if (unavailable() || !current()) return feedback('项目已变化或任务进行中，请稍后重新核对。');
    const name = field.value;
    setOperation(true);
    $('closeModal').disabled = true;
    show('正在重新核对目录', '<p>路径或文件发生变化时将停止移动。</p>');
    const buttons = [
      [
        '清理记录',
        () => {
          closeDialog();
          switchPage('log');
        }
      ],
      ['完成', closeDialog, 'gold']
    ];
    try {
      const result = await api('/api/manual/move', { id, path, confirm: preview.ticket, name });
      if (result?.ok !== true) throw Error('未收到移动结果，请核对原目录和清理记录。');
      show(
        '整个目录已移至废纸篓',
        '<div class="path">' +
          esc(path) +
          '</div>' +
          '<p>请先检查相关应用。清空废纸篓前，可从清理记录尝试恢复到原位置。</p>',
        buttons
      );
    } catch (error) {
      show('未确认移除成功', '<p>' + esc(error.message) + '</p><p>请核对清理记录与原目录，再决定是否重试。</p>', buttons);
    } finally {
      setOperation(false);
      $('closeModal').disabled = false;
      await refresh();
    }
  }
}

export { previewManual };
