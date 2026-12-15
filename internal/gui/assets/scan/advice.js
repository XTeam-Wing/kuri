import { $, closeDialog, show } from '../core/dom.js';
import { dateTime, esc, fmt, size, sum } from '../core/format.js';
import { ico } from '../core/icons.js';
import { state, switchPage } from '../core/session.js';
import { fromCodex, hasArtifacts, manualItem } from '../core/targets.js';
import { settings } from '../pages/providers.js';
import { detail } from './detail.js';
import { deep, group, low, showTreeScope, trees } from './list.js';
import { coverage } from './summary.js';

function analysisView() {
  const all = state.items;
  const candidates = deep();
  const largest = [...candidates].sort((a, b) => b.private - a.private)[0];
  const projects = trees(),
    codex = projects.filter(fromCodex);
  const deps = all.filter(it => it.group === 'deps' && it.path.endsWith('/node_modules'));
  const kpis = [
    ['稳妥方案', low()],
    ['深度方案', candidates],
    ['关联活跃会话', all.filter(it => it.active && it.action === 'trash')]
  ];
  const top = largest
    ? '其中 ' + esc(largest.name) + ' 占 ' + size(largest.private) + '，' + esc(largest.impact) + '。'
    : '';
  const risk = projects.filter(it => it.changed || it.untracked);
  const memo = projects.filter(it => it.context?.threads > 0);
  show(
    '清理建议',
    '<div class="summary">' +
      kpis
        .map(([label, items]) => '<div><span>' + label + '</span><b>' + size(sum(items, 'private')) + '</b></div>')
        .join('') +
      '</div>' +
      '<div class="ai" id="coverage">' +
      coverage() +
      '</div>' +
      '<div id="cleanupRoutes">' +
      '<button data-route="log">废纸篓与恢复记录<span>核对仍占空间的项目 ' +
      ico('next') +
      '</span></button>' +
      '<button data-route="artifacts">工作树内的可核对产物<span>' +
      size(sum(projects.filter(hasArtifacts), 'artifactBytes')) +
      ' · 保留代码 ' +
      ico('next') +
      '</span></button>' +
      '<button data-route="manual">单独确认的应用与依赖<span>' +
      all.filter(manualItem).length +
      ' 项 · 逐项查看 ' +
      ico('next') +
      '</span></button>' +
      '<button data-route="organize">临时目录与工作树<span>按来源和用途归类 ' +
      ico('next') +
      '</span></button>' +
      '<button data-route="docker">Docker 与 Kiri<span>具名卷可单独核对 ' +
      ico('next') +
      '</span></button></div>' +
      '<h3>先看大额可重建项目</h3><p>深度方案包含稳妥方案。' +
      top +
      ' 清理不会自动执行。</p>' +
      '<h3>工作树里也有独立的数据</h3><p>共有 ' +
      projects.length +
      ' 棵工作树，' +
      risk.length +
      ' 棵有未提交或未跟踪内容。' +
      codex.length +
      ' 棵来自 Codex 工作目录。全部工作树中，' +
      memo.length +
      ' 棵匹配到 Codex 会话，' +
      (projects.length - memo.length) +
      ' 棵未关联。未关联不代表闲置。</p>' +
      '<h3>共享依赖容易高估</h3><p>' +
      deps.length +
      ' 个依赖目录合计 ' +
      size(sum(deps, 'size')) +
      '，独占 ' +
      size(sum(deps, 'private')) +
      '。工作树的总占用已经包含这些子项，深度方案只累计可重建的独占部分。</p>' +
      '<h3>最近一次扫描</h3><p>' +
      (state.finished
        ? dateTime(state.finished) +
          ' · ' +
          fmt((state.durationMs || 0) / 1000) +
          ' 秒 · 复用 ' +
          (state.reused || 0) +
          ' 项。'
        : '首次扫描中。') +
      esc(state.docker) +
      '。按住 Option 点重新扫描可强制全量检查。</p>',
    [
      ['返回', closeDialog],
      ['AI 服务设置', () => settings()],
      [
        '查看工作树',
        () => {
          closeDialog();
          $('query').value = '';
          $('groups').querySelector('[data-group="worktree"]').click();
        },
        'mini',
        'git'
      ]
    ]
  );
  $('cleanupRoutes').onclick = e => {
    const route = e.target.closest('[data-route]')?.dataset.route;
    if (!route) return;
    if (route === 'manual') return manualOverview();
    closeDialog();
    if (route === 'log' || route === 'organize') return switchPage(route);
    $('query').value = '';
    $('groups')
      .querySelector('[data-group="' + (route === 'docker' ? 'docker' : 'worktree') + '"]')
      .click();
    showTreeScope(route === 'artifacts' ? 'artifacts' : 'all');
  };
}

function manualOverview() {
  const list = state.items.filter(manualItem).sort((a, b) => b.private - a.private);
  show(
    '单独确认的应用与依赖',
    '<p>按独占空间排序。每项需要单独核对用途和目录名，不计入深度方案。</p><div id="cleanupRoutes">' +
      (list
        .map(
          i =>
            '<button data-inspect="' +
            esc(i.id) +
            '">' +
            esc(i.name) +
            '<span>' +
            size(i.private) +
            ' ' +
            ico('next') +
            '</span></button>'
        )
        .join('') || '<p>当前没有可单独确认的目录。</p>') +
      '</div>',
    [['返回建议', analysisView]]
  );
  $('cleanupRoutes').onclick = e => {
    const id = e.target.closest('[data-inspect]')?.dataset.inspect;
    if (id) detail(id);
  };
}

function explain() {
  if (group === 'worktree')
    return show(
      '如何核对工作树',
      '<h3>整理产物</h3><p>只列出 .local 下由 Git 忽略、至少 72 小时未修改、已分配空间至少 1 MB 且测得独占空间的候选文件。按类型和元数据识别，未查看文件内容。压缩包、日志和实验结果可能是唯一副本。</p><h3>核对整树</h3><p>满足 Git 登记、合入、未修改和忽略项检查后，才能单独确认移走整个工作目录。当前筛选范围内的独占量单独统计，不与普通清理方案相加。</p><h3>清理后</h3><p>项目先进入废纸篓，栗子不会自动清空。请确认工作成果完整，再决定是否清空废纸篓。</p>',
      [['知道了', closeDialog, 'gold']]
    );
  show(
    '如何判断可释放空间',
    '<h3>目录占用与独占空间</h3><p>macOS 的 APFS 允许多个目录共享数据块。栗子仅累加方案内项目的独占字节。共享块、未知量、整个工作树和 Docker 内部用量不计入。</p><h3>稳妥和深度</h3><p>稳妥方案包含至少 7 天未修改的低风险缓存。深度方案额外列出近期可重建缓存和至少 7 天未改动、独占不少于 10 MB 的项目依赖。建议保留的项目也能手动选择并强制删除。</p><h3>移到废纸篓后</h3><p>清空废纸篓才会真正释放空间。请先确认软件和项目工作正常。清理后应用可能重新创建缓存。</p><p>扫描范围为当前用户的常见开发目录、应用缓存及本机容器引擎。容量采用十进制 GB。</p>',
    [['知道了', closeDialog, 'gold']]
  );
}

export { analysisView, explain };
