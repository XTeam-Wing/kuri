import { api } from '../core/api.js';
import { $, closeDialog, feedback, modal, setText, show } from '../core/dom.js';
import { dateTime, esc, size, when } from '../core/format.js';
import { appIcon, ico } from '../core/icons.js';
import { operation, refresh, setOperation, short, switchPage } from '../core/session.js';
import { validAI } from '../core/targets.js';
import { number, sourceOf } from './organize-view.js';
import { providers, settings } from './providers.js';

const apiPost = (path, body) => api('/api/organize' + path, body);
async function moveTemp(endpoint, body) {
  if (operation) return;
  setOperation(true);
  $('closeModal').disabled = true;
  const count = body.ids.length,
    token = { confirm: body.confirm };
  const batch = endpoint === '/move' && count > 1;
  let finished = false,
    progressTimer;
  async function requestStop() {
    stop.disabled = true;
    try {
      await apiPost('/stop', token);
      if (!finished) setText(stop, '正在停止…');
    } catch (error) {
      if (!finished) {
        stop.disabled = false;
        feedback(error.message);
      }
    }
  }
  show(
    batch ? '正在逐项核对临时项' : '正在重新核对临时项',
    batch
      ? '<progress id="orgProgress" value="0" max="' +
          count +
          '"></progress><p role="status" id="orgProgressLabel">已核对 0 / ' +
          count +
          ' 项</p>'
      : '<p>再次检查目录身份和文件变化。其他临时项保持原位。</p>',
    batch ? [['完成当前项后停止', requestStop]] : []
  );
  const stop = $('modalFoot').lastElementChild;
  async function progress() {
    try {
      const data = await apiPost('/status', token);
      if (finished) return;
      $('orgProgress').value = data.checked;
      setText(
        $('orgProgressLabel'),
        '已核对 ' + data.checked + ' / ' + count + ' 项　·　已移至废纸篓 ' + data.moved + ' 项'
      );
      if (data.stopping) {
        stop.disabled = true;
        setText(stop, '正在停止…');
      }
    } catch {
      /* Status is optional. Only the move response determines the outcome. */
    }
    if (!finished) progressTimer = setTimeout(progress, 700);
  }
  if (batch) progressTimer = setTimeout(progress, 400);
  try {
    const result = await apiPost(endpoint, body);
    const rest = count - result.moved;
    outcome('已移至废纸篓 ' + result.moved + ' 项' + (rest ? ' · ' + rest + ' 项未完成' : ''), result.failed || []);
  } catch (error) {
    outcome('未能确认整理结果', [error.message]);
  } finally {
    finished = true;
    clearTimeout(progressTimer);
    setOperation(false);
    $('closeModal').disabled = false;
    refresh();
  }
}

function outcome(title, errors) {
  show(
    title,
    errors.map(error => '<p class="confirmtext">' + esc(error) + '</p>').join('') +
      '<p>请核对原路径与清理记录。清空废纸篓前，可从清理记录尝试恢复。</p>',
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
}

// All temporary items can be inspected. Only server-issued tickets can
// authorize moves; an analysis result cannot change eligibility.

function reveal(it, group) {
  return group.area === 'temp' ? apiPost('/reveal', { id: group.id, ids: [it.id] }) : api('/api/reveal', { path: it.path });
}

function localAnalysis(report) {
  const ranked = validAI(report);
  return (
    '<div class="ai org-report"><div class="aihead">' +
    ico(ranked ? 'spark' : 'info') +
    (ranked ? esc(providers.label(report.provider)) + ' · AI 摘要' : '基础规则') +
    '</div><p>' +
    esc(report.ai || report.reason || '用途暂时无法确认。') +
    '</p><p class="reportNote">' +
    (ranked ? '仅发送去标识的用途、时间与容量区间和状态等信息。' : '未使用模型结果。') +
    '</p></div>'
  );
}

function createInspector({ currentMember, isTemp, manual, measured }) {
  function inspect(it, group, report = null) {
    const source = group.area === 'temp' ? '临时项' : '代码目录';
    const status = !isTemp()
      ? it.active
        ? '关联活跃会话，仅查看'
        : '普通目录，仅查看'
      : manual(it)
        ? '需单独确认，不可批量选择'
        : it.eligible
          ? '可批量核对'
          : '受保护，仅查看';
    const warning = report?.warning || it.warning;
    const purpose = report?.purpose || it.purpose;
    const buttons = [
      ['关闭', closeDialog],
      ['访达定位', () => reveal(it, group), 'mini', 'folder']
    ];
    if (manual(it)) buttons.push(['手动移除', () => previewOne(it, group, report), 'mini manualAction', 'trash']);
    show(
      report ? '临时项分析' : source + '详情',
      '<div class="rowtop">' +
        appIcon('folder') +
        '<strong>' +
        esc(it.name) +
        '</strong><span class="spacer"></span>' +
        (isTemp()
          ? '<button class="analyzeButton" id="orgAnalyze">' + ico('spark') + (report ? '重新分析' : 'AI 分析') + '</button>'
          : '') +
        '</div>' +
        '<div class="path">' +
        esc(it.path) +
        '</div><div class="summary"><div><span>目录占用</span><b>' +
        (measured(it) ? size(it.size) : '未计量') +
        '</b></div>' +
        '<div><span>独占空间</span><b>' +
        (measured(it) ? size(it.private) : '—') +
        '</b></div><div><span>最近修改</span><b>' +
        when(it) +
        '</b></div></div>' +
        (report ? localAnalysis(report) : '') +
        '<h3>' +
        esc(status) +
        '</h3>' +
        (purpose ? '<p>用途　' + esc(purpose) + '</p>' : '') +
        '<p>' +
        esc(report?.reason || it.reason || '未能确认本项是否可恢复，暂时保留。') +
        '</p>' +
        (warning ? '<p class="confirmtext">' + esc(warning) + '</p>' : '') +
        '<h3>' +
        esc(group.title) +
        ' · ' +
        esc(short(sourceOf(group))) +
        '</h3><p>' +
        esc(group.reason) +
        '</p>' +
        (!report && group.ai
          ? '<div class="ai"><div class="aihead">' +
            ico('spark') +
            ' 分组判断 · ' +
            esc(providers.label(group.provider)) +
            '</div><p>' +
            esc(group.ai) +
            '</p></div>'
          : ''),
      buttons
    );
    if (report || manual(it)) modal.classList.add('wide');
    if (!isTemp()) return;
    const analyze = $('orgAnalyze');
    analyze.onclick = async () => {
      if (!currentMember(group, it)) return feedback('分组已更新，请返回后重新查看。');
      const payload = providers.payload();
      if (!payload)
        return settings(() => {
          if (currentMember(group, it)) inspect(it, group);
        });
      analyze.disabled = true;
      setText(analyze, '分析中…');
      try {
        const data = await apiPost('/analyze', { id: group.id, ids: [it.id], ...payload });
        if (modal.open && analyze.isConnected && currentMember(group, it)) inspect(it, group, data);
      } catch (error) {
        if (modal.open && analyze.isConnected) feedback(error.message);
      } finally {
        if (analyze.isConnected) {
          analyze.disabled = false;
          setText(analyze, 'AI 分析');
        }
      }
    };
  }

  async function previewOne(it, group, report = null) {
    if (operation) return;
    if (!currentMember(group, it) || !manual(it)) return feedback('该项受保护或已变化，请重新核对。');
    const back = () => inspect(it, group, report);
    setOperation(true);
    $('closeModal').disabled = true;
    show('核对单个临时目录', '<p>正在检查目录身份和文件变化，尚未移动任何内容。</p>');
    let preview;
    try {
      preview = await apiPost('/preview', { id: group.id, ids: [it.id] });
      if (
        !preview?.ticket ||
        preview.path !== it.path ||
        !preview.basename ||
        preview.basename !== it.path.split('/').at(-1) ||
        !currentMember(group, it)
      ) {
        throw Error('目录信息已变化，请刷新归类后重新核对。');
      }
    } catch (error) {
      show('暂时无法移除', '<p>' + esc(error.message) + '</p>', [
        ['关闭', closeDialog],
        ['返回详情', back, 'gold']
      ]);
      return;
    } finally {
      setOperation(false);
      $('closeModal').disabled = false;
    }
    const { basename, path } = preview,
      expires = Date.now() + 3 * 60 * 1000;
    const metrics = [
      ['占用空间', size(preview.size)],
      ['独占空间', size(preview.private)],
      ['目录内文件', number(preview.files)],
      ['最近修改', preview.modified ? dateTime(preview.modified) : when(it)]
    ];
    show(
      '单独确认移除整个临时目录',
      '<div class="rowtop">' +
        appIcon('folder') +
        '<strong>' +
        esc(preview.name || it.name) +
        '</strong></div>' +
        '<div class="path manualPath"><bdi>' +
        esc(path) +
        '</bdi></div>' +
        '<div class="summary manualStats">' +
        metrics.map(([label, value]) => '<div><span>' + label + '</span><b>' + esc(value) + '</b></div>').join('') +
        '</div>' +
        (report ? localAnalysis(report) : '') +
        '<div class="manualRisk"><strong>将整个目录和其中的文件移至废纸篓</strong><p>' +
        esc(preview.impact || it.reason) +
        '</p>' +
        '<p>' +
        esc(preview.warning || it.warning || '目录可能含有唯一副本，请先核对全部内容并备份。') +
        '</p>' +
        '<p>清空废纸篓后，无法通过栗子恢复。不处理批选清单中的其他项目。</p></div>' +
        '<label class="manualLabel" for="orgManualName">请输入完整目录名 <bdi>' +
        esc(basename) +
        '</bdi> 确认</label>' +
        '<input id="orgManualName" type="text" autocorrect="off" autocapitalize="none" autocomplete="off" spellcheck="false" aria-describedby="orgMatch">' +
        '<small id="orgMatch" role="status">区分大小写及空格，必须完全一致。</small>',
      [
        ['返回详情', back],
        ['访达定位', () => reveal(it, group), 'mini', 'folder'],
        ['移至废纸篓', execute, 'gold', 'trash']
      ]
    );
    modal.classList.add('wide');
    const field = $('orgManualName'),
      submit = $('modalFoot').lastElementChild;
    submit.disabled = true;
    function verify() {
      const match = field.value === basename;
      submit.disabled = !match;
      field.setAttribute('aria-invalid', !!field.value && !match);
      setText(
        $('orgMatch'),
        match
          ? '名称一致，提交后将再次核对。'
          : field.value
            ? '名称不一致，请检查大小写和空格。'
            : '区分大小写及空格，必须完全一致。'
      );
    }
    field.oninput = e => {
      if (e.isComposing) {
        submit.disabled = true;
        return;
      }
      verify();
    };
    field.oncompositionend = verify;
    async function execute() {
      if (operation || submit.disabled || !field.isConnected || field.value !== basename) return;
      if (Date.now() >= expires) return feedback('核对已过期，请返回详情重新核对。');
      if (!currentMember(group, it) || !manual(it)) return feedback('项目已发生变化，请重新核对。');
      await moveTemp('/manual', { id: group.id, ids: [it.id], name: field.value, confirm: preview.ticket, path });
    }
  }

  return { inspect, previewOne };
}

export { apiPost, createInspector, moveTemp, reveal };
