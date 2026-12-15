import { kuriActivity } from './activity.js';
import { $, render, setText } from '../core/dom.js';
import { esc, fmt, size } from '../core/format.js';
import { ico } from '../core/icons.js';
import { state } from '../core/session.js';

// The sky and progress track stay mounted for the whole scan. Updating a
// count must not reset animation, steal focus, or restart the clock.

const reduced = matchMedia('(prefers-reduced-motion: reduce)');
const acorn =
  '<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" stroke-linecap="round"><g transform="rotate(28 12 12)"><path d="M5 10c0 7 4 9 7 11 3-2 7-4 7-11M4 10C2 5 8 5 12 5s10 0 8 5H4ZM12 5q0-3 3-4M8 13q.2 2 2 3"/></g></svg>';
const stages = ['扫描磁盘', '文件归类', '智能分析', '审核清单'];
const stageTitle = ['正在扫描磁盘', '正在归类文件', '正在分析清理范围'];
let tick, stamp, lastPhase, frame, lastBytes;

function template() {
  const wisps = Array.from(
    { length: 16 },
    (_, i) =>
      '<i style="--x:' +
      (40 + ((i * 7.32) % 59)) +
      '%;--y:' +
      (24 + ((i * 19) % 75)) +
      '%;--lag:-' +
      i * 1.03 +
      's;--period:' +
      (6 + (i % 5)) +
      's"></i>'
  ).join('');
  return (
    '<header id="auScene" aria-label="栗子智能清理">' +
    '<div class="k-landscape" aria-hidden="true"><img class="k-forest" src="forest.png" alt="" draggable="false"><div class="k-light"></div><i class="k-comet"></i><div class="k-fireflies">' +
    wisps +
    '</div></div>' +
    '<div class="k-copy">' +
    '<div class="k-kicker">' +
    acorn +
    '<span id="kLabel"></span></div>' +
    '<div id="auMetric"></div>' +
    '<div id="auStatus" role="status" aria-live="polite"></div>' +
    '<div id="auSteps"></div>' +
    '<div class="k-controls"><div id="auActions"></div><span id="kTimer"></span></div>' +
    '</div></header>'
  );
}

function clock() {
  const seconds = Math.max(0, Math.floor((Date.now() - stamp) / 1000));
  const pad = x => String(x).padStart(2, '0');
  setText($('kTimer'), pad(Math.floor(seconds / 60)) + ':' + pad(seconds % 60));
}

function pause() {
  clearInterval(tick);
  tick = 0;
  cancelAnimationFrame(frame);
  frame = 0;
  lastBytes = undefined;
  kuriActivity.stop();
}

function navigate(next) {
  navigateMarker();
  reveal($(next + 'Page'), 7);
}

function reveal(el, offset = 10) {
  if (!el || reduced.matches || !el.animate) return;
  el.animate(
    [
      { opacity: 0.42, transform: 'translateY(' + offset + 'px)' },
      { opacity: 1, transform: 'translateY(0)' }
    ],
    { duration: 330, easing: 'cubic-bezier(.18,.83,.24,1)' }
  );
}

function metric(bytes) {
  const host = $('auMetric');
  const previous = lastBytes;
  if (host.querySelector('.k-number') && previous === bytes) return;
  lastBytes = bytes;
  cancelAnimationFrame(frame);
  frame = 0;
  render('auMetric', '<strong class="k-number"></strong><small class="k-unit"></small>');
  const number = host.firstElementChild,
    unit = host.lastElementChild;
  const [value, suffix] = size(bytes).split(' ');
  number.setAttribute('aria-label', value + ' ' + suffix);
  setText(unit, suffix);
  if (reduced.matches || document.hidden || previous === undefined || !bytes || bytes === previous) {
    setText(number, value);
    return;
  }
  const start = performance.now(),
    from = Math.min(previous, bytes * 3),
    den = Math.pow(1000, ['B', 'KB', 'MB', 'GB', 'TB'].indexOf(suffix));
  const draw = now => {
    const t = Math.min(1, Math.max(0, (now - start) / 310));
    setText(number, t < 1 ? fmt((bytes + (from - bytes) * Math.pow(1 - t, 3)) / den) : value);
    frame = t < 1 ? requestAnimationFrame(draw) : 0;
  };
  frame = requestAnimationFrame(draw);
}

function paint(plan, stats) {
  const { phase, message, background, completed, total, moved } = plan;
  const { ready, locked, action, selected, bytes, manual, ai } = stats;
  const root = $('autoPage'),
    live = phase === 'scanning' || phase === 'analyzing';
  const running = live || phase === 'moving';
  const stage = phase === 'analyzing' || plan.stage === 'verify' ? 2 : plan.stage === 'organize' ? 1 : 0;
  const changed = phase !== lastPhase;
  root.dataset.phase = phase;
  root.classList.toggle('is-live', live);
  $('scanActivity').hidden = !live;
  root.querySelector('.au-panel').hidden = live;
  $('auFoot').hidden = live || !ready || !plan.rows?.length;
  root.classList.toggle('is-result', !live && (!ready || !plan.rows?.length));
  if (live) kuriActivity.render($('scanActivity'), state || {}, plan);
  else kuriActivity.stop();
  if (running) {
    stamp = plan.started || stamp || Date.now();
    clock();
    if (!tick) tick = setInterval(clock, 1000);
  } else {
    clearInterval(tick);
    tick = 0;
  }
  $('kTimer').hidden = !running;
  if (!ready) {
    cancelAnimationFrame(frame);
    frame = 0;
    lastBytes = undefined;
  }
  const mode = background ? 'AI 正在补充说明' : ai ? 'AI 已总结 ' + ai.toLocaleString('zh-CN') + ' 项' : '本机分析';
  let label,
    title,
    info = message || '';
  if (live) {
    label = '栗子 · 智能清理';
    title = stageTitle[stage];
  } else if (ready && !plan.rows?.length) {
    lastBytes = undefined;
    label = '栗子 · 智能清理';
    title = '扫描完成';
    info = '暂无可清理的项目。';
  } else if (ready) {
    label = '已选项目 · 独占空间';
    metric(bytes);
    info =
      '已选 ' +
      selected.toLocaleString('zh-CN') +
      ' 项' +
      (manual ? '　·　' + manual.toLocaleString('zh-CN') + ' 项待复核' : '');
  } else if (phase === 'moving') {
    label = '正在永久删除';
    title = (completed || 0) + ' / ' + total + ' 项';
  } else if (phase === 'done') {
    label = '清理结果';
    title = moved ? '已删除 ' + moved + ' 项' : '本次未删除项目';
    info = plan.failed?.length ? '部分项目未处理，请核对下方原因。' : '永久删除已完成，文件未经过废纸篓。';
  } else {
    label = '栗子 · 智能清理';
    title = plan.executionError
      ? '清理未完成'
      : /停止/.test(message)
        ? '扫描已停止'
        : /过期/.test(message)
          ? '清单已过期'
          : '本次分析未完成';
  }
  setText($('kLabel'), label);
  if (!ready || !plan.rows?.length)
    render(
      'auMetric',
      '<strong>' +
        esc(title) +
        '</strong>' +
        (live ? '<span class="k-dots" aria-hidden="true"><i></i><i></i><i></i></span>' : '')
    );
  const detail =
    ready &&
    message &&
    (background || plan.expired || /跳过|核实|未进入|失败|未完成|不可用|取消|停止|未能|未预选|错误/.test(message));
  const reason = plan.expired
    ? '清单已过期，需重新分析'
    : /失败|未完成|不可用|未能|未预选|错误/.test(message || '')
      ? '部分未完成'
      : '';
  render(
    'auStatus',
    '<span>' +
      esc(info) +
      '</span>' +
      (detail
        ? '<button class="k-notice" data-au="explain-scan" title="' +
          esc(message) +
          '" aria-label="查看分析说明">' +
          ico('info') +
          reason +
          '</button>'
        : '')
  );
  $('auSteps').hidden = !running;
  if (live) {
    render(
      'auSteps',
      stages
        .map(
          (name, i) =>
            '<span class="' +
            (i < stage ? 'past' : i === stage ? 'now' : 'next') +
            '" ' +
            (i === stage ? 'aria-current="step"' : '') +
            '><i><b></b></i>' +
            name +
            '</span>'
        )
        .join('')
    );
    const determinate = phase === 'analyzing' && total > 0;
    $('auSteps').classList.toggle('has-total', determinate);
    if (determinate) $('auSteps').style.setProperty('--ratio', Math.min(1, Math.max(0, completed / total)));
  } else if (running) {
    render(
      'auSteps',
      '<progress max="' + Number(total || 1) + '" value="' + Number(completed || 0) + '" aria-label="已核对项目"></progress>'
    );
  }
  const stopLabel = phase === 'moving' ? '停止执行' : phase === 'scanning' ? '停止扫描' : '停止分析';
  const stop = action('stop', stopLabel, '', 'mini k-stop', locked);
  const refresh = action('refresh', '重新分析', 'refresh', 'mini', locked);
  const settings =
    '<button data-au="settings" class="link k-model" aria-label="AI 服务设置" title="AI 服务设置">' +
    ico(ai ? 'spark' : 'settings') +
    mode +
    ico('down') +
    '</button>';
  render('auActions', running ? stop : (background && ready ? stop : refresh) + settings);
  if (changed && lastPhase) {
    reveal($('auMetric'), 6);
    if (!live) reveal(root.querySelector('.au-panel'), 16);
  }
  lastPhase = phase;
}

function navigateMarker() {
  const nav = document.querySelector('#header nav'),
    active = nav.querySelector('.active');
  if (!active) return;
  nav.style.setProperty('--nav-width', active.offsetWidth + 'px');
  nav.style.setProperty('--nav-x', active.offsetLeft + 'px');
  nav.classList.add('has-marker');
}
new ResizeObserver(navigateMarker).observe(document.querySelector('#header nav'));
navigateMarker();
const kuriScene = { template, paint, navigate, pause, reveal, acorn };

export { kuriScene };
