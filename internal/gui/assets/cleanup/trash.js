import { previewForced } from './force.js';
import { api } from '../core/api.js';
import { $, closeDialog, modal, show } from '../core/dom.js';
import { esc, size, sum } from '../core/format.js';
import { appIcon, ico } from '../core/icons.js';
import { operation, picked, refresh, selected, setOperation, short, state, switchPage } from '../core/session.js';
import { canMove, projectItem, summary, validAI } from '../core/targets.js';
import { selection, table, toggle } from '../scan/list.js';
import { aiLabel, localFacts } from '../scan/summary.js';

function preset(items) {
  if (state.scanning || operation || !items.length) return;
  selected.clear();
  for (const item of items) selected.add(item.id);
  selection();
  table();
  plan(false);
}

function plan(confirming) {
  const list = picked().sort((first, second) => second.private - first.private);
  if (!list.length) {
    closeDialog();
    return;
  }
  if (list.some(i => !canMove(i))) return previewForced(list);
  const rows = list
    .map(
      item =>
        '<div class="choice">' +
        appIcon(item.icon) +
        '<div class="nametext"><strong>' +
        esc(item.name) +
        '</strong><small><bdi>' +
        esc(short(item.path)) +
        '</bdi></small>' +
        '<div class="choiceSummary" data-live="' +
        esc(item.id) +
        '"><em data-label>' +
        esc(aiLabel(item)) +
        '</em>　<span data-summary>' +
        esc(summary(item)) +
        '</span></div>' +
        '<details class="verification"' +
        (projectItem(item) ? ' open' : '') +
        '><summary>本机依据与清理影响</summary>' +
        localFacts(item) +
        '</details></div><b>' +
        size(item.private) +
        '</b><button class="link" data-remove="' +
        item.id +
        '" aria-label="移出清单">' +
        ico('close') +
        '</button></div>'
    )
    .join('');
  const count = list.filter(item => item.risk === 'review').length;
  const buttons = [['返回', closeDialog]];
  if (!state.scanning)
    buttons.push([confirming ? '确认移至废纸篓' : '继续确认', confirming ? commit : () => plan(true), 'gold', 'trash']);
  const top = list[0],
    aiCount = list.filter(validAI).length;
  const deps = list.filter(it => it.group === 'deps').length;
  show(
    (confirming ? '确认移至废纸篓' : '清理方案') + ' · ' + list.length + ' 项',
    '<div class="ai overview"><div class="aihead">' +
      ico('spark') +
      '<span id="planCoverage">' +
      (aiCount ? 'AI 已总结 ' + aiCount + ' 项' : '基础规则') +
      '</span><span class="spacer"></span>预计释放 ' +
      size(sum(list, 'private')) +
      '</div><p>最大项为 ' +
      esc(top.name) +
      '，占 ' +
      size(top.private) +
      '。' +
      (deps ? '包含 ' + deps + ' 个项目依赖目录，构建前需重新安装。' : '不含项目依赖。') +
      '整棵工作树和容器数据不在此清单中。</p></div><p>需自行清空废纸篓后才会释放空间。可逐项移出清单。</p>' +
      (count
        ? '<p class="confirmtext">其中 ' +
          count +
          ' 项需要复核。请先停止相关构建、退出对应应用，确认这些内容可以重新生成。</p>'
        : '') +
      (state.scanning ? '<p>扫描完成后再执行清理。</p>' : '') +
      rows,
    buttons
  );
  modal.classList.add('wide');
  $('modalBody')
    .querySelectorAll('[data-remove]')
    .forEach(
      button =>
        (button.onclick = () => {
          toggle(button.dataset.remove);
          plan(confirming);
        })
    );
}

async function commit() {
  if (operation || state.scanning) return;
  setOperation(true);
  show('正在核对目录', '<p>将跳过内容有变化、路径失效或无法完整读取的项目。</p>');
  $('closeModal').disabled = true;
  try {
    const res = await api('/api/trash', { ids: picked().map(i => i.id), confirm: 'trash' });
    selected.clear();
    show(
      '已移至废纸篓 ' + res.moved + ' 项',
      '<p>请确认应用运行正常后再自行清空废纸篓。</p>' +
        res.failed.map(msg => '<p class="confirmtext">' + esc(msg) + '</p>').join(''),
      [
        [
          '查看记录',
          () => {
            closeDialog();
            switchPage('log');
          }
        ],
        ['完成', closeDialog, 'gold']
      ]
    );
  } catch (error) {
    show('清理未完成', '<p>' + esc(error.message) + '</p>', [['返回', closeDialog]]);
  } finally {
    setOperation(false);
    $('closeModal').disabled = false;
    await refresh();
  }
}

export { plan, preset };
