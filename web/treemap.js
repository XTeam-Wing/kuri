(() => {
  'use strict';

  const glyphs = {
    back: '<path d="M15 5l-7 7 7 7"/>',
    up: '<path d="M12 20V4m-7 7 7-7 7 7"/>',
    next: '<path d="M9 5l7 7-7 7"/>',
    refresh: '<path d="M20 11a8 8 0 1 0-2.2 6.5M20 5v6h-6"/>',
    home: '<path d="M3 11l9-8 9 8M5 9v11h5v-6h4v6h5V9"/>',
    folder: '<path fill="currentColor" fill-opacity=".2" d="M2 6.5a2 2 0 0 1 2-2h5l2.5 3H20a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2z"/><path d="M2 10.5h20"/>',
    file: '<path d="M14 3H6a1 1 0 0 0-1 1v16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V8l-5-5Zm0 0v6h5M9 13h6m-6 4h5"/>',
    map: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M11 4v16m0-9h10"/>',
    list: '<path d="M8 6h13M8 12h13M8 18h13M3 6h.4M3 12h.4M3 18h.4"/>',
    search: '<circle cx="10" cy="10" r="6.5"/><path d="m15 15 6 6"/>',
    close: '<path d="M6 6l12 12M6 18 18 6"/>',
    more: '<path stroke-width="3.1" d="M5 12h.01M12 12h.01M19 12h.01"/>',
    reveal: '<path d="M13 4H6a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-7M11 13l9-9m-6 0h6v6"/>',
    stack: '<path d="m2 8 10-5 10 5-10 5zM2 12l10 5 10-5M2 16l10 5 10-5"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5m0-9v.2"/>',
  };
  const icon = key => `<svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">${glyphs[key]}</svg>`;
  const button = (action, image, title) => `<button data-act="${action}" aria-label="${title}" title="${title}">${icon(image)}</button>`;
  const label = value => window.esc(String(value)).replaceAll('"', '&quot;');
  const fmt = bytes => window.size(bytes || 0);
  const count = value => Number(value || 0).toLocaleString('zh-CN');
  const parentOf = path => path.slice(0, path.lastIndexOf('/'));
  const palette = ['blue', 'iris', 'teal', 'honey', 'plum', 'lake', 'sage', 'violet'];

  // Squarified treemap. Pick rows in descending area order along the short
  // side, stopping when the worst aspect ratio would get worse. Gaps are
  // applied after subdivision and never change the weight of later items.
  function rectangles(items, width, height) {
    const sum = items.reduce((n, v) => n + v.size, 0);
    if (!sum || width <= 0 || height <= 0) return [];
    const area = items.map(v => v.size * width * height / sum);
    const result = [];
    let x = 0, y = 0, start = 0;
    while (start < area.length) {
      const vertical = width > height;
      const side = Math.min(width, height);
      let best = Infinity, row = 0, end = start;
      while (end < area.length) {
        const total = row + area[end];
        const squared = (total / side) ** 2;
        const score = Math.max(area[start] / squared, squared / area[end]);
        if (score > best) break;
        best = score;
        row = total;
        end++;
      }
      const depth = end === area.length ? Math.max(width, height) : row / side;
      let offset = 0;
      for (let i = start; i < end; i++) {
        const span = i === end - 1 ? side - offset : area[i] / depth;
        result.push(vertical
          ? { x, y: y + offset, w: depth, h: span }
          : { x: x + offset, y, w: span, h: depth });
        offset += span;
      }
      if (vertical) { x += depth; width -= depth; }
      else { y += depth; height -= depth; }
      start = end;
    }
    return result;
  }

  // Match the server's bounded, window-local map cache. Each directory owns
  // its view state and at most one request, even across rapid tab switches.
  const views = new Map();
  let page, observer, timer, view, active = false;
  let snapshot, path = '', mode = 'map', error = '', menuPath = '';
  let history = [], crumbs = [], nodes = [], filtered = [], remainder = [], subset = null;
  let limit = 120;
  const $ = selector => page.querySelector(selector);
  const action = name => $(`[data-act="${name}"]`);
  const isPrivate = item => {
    const rel = item.path.slice(window.userHome().length + 1);
    return item.dir && !item.size && !item.files && !item.errors &&
      /^(Desktop|Documents|Downloads|Pictures|Music|Movies|\.Trash|Library\/(Mail|Calendars|Messages|Safari|CloudStorage|Mobile Documents|Photos|Containers|Group Containers|Accounts|PersonalizationPortrait|Assistant|HomeKit|Application Support\/(AddressBook|MobileSync|com\.apple\.TCC|CallHistoryDB|CallHistoryTransactions|Knowledge|CloudDocs|FileProvider)))$/.test(rel);
  };
  const amount = item => item.errors && !item.size ? '无法读取' : isPrivate(item) ? '按需统计'
    : !snapshot.done && !item.size && item.dir && !item.files ? '统计中' : fmt(item.size);
  const exclusive = item => item.unknown || isPrivate(item) || (item.errors && !item.size)
    || (!snapshot.done && item.dir && !item.files) ? '—' : fmt(item.private);
  const modified = item => item.modified ? new Date(item.modified * 1000).toLocaleDateString('zh-CN') : '—';

  function mount() {
    page = document.getElementById('mapPage');
    page.innerHTML = `
      <div class="tm-toolbar">
        <div class="tm-nav">${button('back', 'back', '返回') + button('up', 'up', '上一级')}</div>
        <div class="tm-crumbs" role="navigation" aria-label="当前位置"></div>
        ${button('refresh', 'refresh', '重新统计此目录')}
        <div class="tm-search">${icon('search')}<input type="text" placeholder="查找当前层级" aria-label="查找当前层级" spellcheck="false">${button('clear', 'close', '清除搜索')}</div>
        <div class="tm-modes">${button('map', 'map', '面积图') + button('list', 'list', '列表')}</div>
      </div>
      <div class="tm-summary"></div>
      <div class="tm-body">
        <div class="tm-list"><div class="tm-head"></div><div class="tm-rows"></div></div>
        <div class="tm-chart" aria-label="按已分配空间绘制的面积图"></div>
      </div>
      <div class="tm-footer"></div>
      <div class="tm-menu" hidden><button data-act="target" hidden></button><button data-act="reveal">${icon('reveal')}在访达中显示</button></div>`;
    page.addEventListener('click', click);
    page.addEventListener('pointerover', e => {
      const item = e.target.closest('[data-key]');
      if (!item || item.contains(e.relatedTarget)) return;
      const other = item.classList.contains('tm-row') ? '.tm-cell' : '.tm-row';
      $(other + '[data-key="' + item.dataset.key + '"]')?.classList.add('tm-linked');
    });
    page.addEventListener('pointerout', e => {
      const item = e.target.closest('[data-key]');
      if (item && !item.contains(e.relatedTarget)) $('.tm-linked')?.classList.remove('tm-linked');
    });
    page.addEventListener('contextmenu', e => {
      const item = e.target.closest('[data-key]');
      if (!item) return;
      e.preventDefault();
      showMenu(nodes[Number(item.dataset.key)].path, e.clientX, e.clientY);
    });
    page.addEventListener('keydown', e => {
      if (e.key === 'Escape') {
        if (!$('.tm-menu').hidden) hideMenu();
        else if ($('input').value) clearSearch();
        else if (subset) resetSubset();
      }
    });
    $('input').addEventListener('input', () => { limit = 120; subset = null; render(true); });
    $('.tm-rows').addEventListener('scroll', hideMenu);
    document.addEventListener('pointerdown', e => {
      if (active && !e.target.closest('#mapPage .tm-menu')) hideMenu();
    });
    observer = new ResizeObserver(() => { if (active) { draw(); footer(); hideMenu(); } });
  }

  function navigation() {
    const home = window.userHome();
    crumbs = [{ name: '主目录', path: home }];
    for (const part of path.slice(home.length).split('/').filter(Boolean)) {
      crumbs.push({ name: part, path: crumbs[crumbs.length - 1].path + '/' + part });
    }
    $('.tm-crumbs').innerHTML = crumbs.map((c, i) => {
      if (i && i < crumbs.length - 3) return i === 1 ? `${icon('next')}<span>…</span>` : '';
      return `${i ? icon('next') : ''}<button data-act="crumb" data-index="${i}" title="${label(c.path)}">${i ? '' : icon('home')}<span>${label(c.name)}</span></button>`;
    }).join('');
    action('back').disabled = !history.length && !subset;
    action('up').disabled = path === home && !subset;
    action('clear').hidden = !$('input').value;
    for (const m of ['list', 'map']) action(m).setAttribute('aria-pressed', String(mode === m));
    page.classList.toggle('tm-list-only', mode === 'list');
  }

  function summary() {
    const r = snapshot?.root;
    const target = window.targetAt(path);
    const metric = (name, value, hint = '') => `<span class="tm-metric" title="${label(hint)}">${name}<b>${value}</b></span>`;
    const name = path === window.userHome() ? '主目录' : path.split('/').pop();
    $('.tm-summary').innerHTML = `
      <h2 title="${label(path)}">${icon('folder')}<span>${label(name)}</span></h2>
      ${button('finder', 'reveal', '在访达中显示当前目录')}
      ${target ? '<button data-act="detail" class="tm-detail">'+icon('info')+(target.ai?'AI 总结':'查看用途')+'</button>' : ''}
      ${metric('已分配', r ? fmt(r.size) : '—', '按实际分配的数据块计量，同一目录树的硬链接仅计一次')}
      ${metric('独占', r ? (r.unknown ? '≥ ' : '') + fmt(r.private) : '—', r?.unknown ? fmt(r.unknown) + ' 的独占量未知' : 'APFS 私有空间，不含被快照、克隆或外部硬链接共享的块')}
      ${metric('文件', r ? count(r.files) : '—')}`;
  }

  function empty() {
    const failed = error || snapshot?.error;
    const msg = failed || (!snapshot?.done ? '正在统计目录…' : !filtered.length && $('input').value
      ? '当前层级没有匹配项' : filtered.some(isPrivate) ? '选择左侧目录后统计' : filtered.length ? '没有可绘制的已分配空间' : '此目录为空');
    return `<div class="tm-empty">${icon(failed ? 'info' : 'folder')}<span>${label(msg)}</span>${failed ? '<button data-act="refresh">重试</button>' : ''}</div>`;
  }

  function rows(reset) {
    const box = $('.tm-rows');
    const scroll = reset ? 0 : box.scrollTop;
    $('.tm-head').innerHTML = `<span>名称</span><span>已分配 ↓</span><span class="tm-extra">独占</span><span class="tm-extra">最近修改</span>`;
    box.innerHTML = filtered.slice(0, limit).map(v => `
      <div class="tm-row tm-${v.tone}" data-key="${v.key}">
        <button data-act="enter" class="tm-entry" title="${label(v.path)}">
          <span class="tm-name">${icon(v.dir ? 'folder' : 'file')}<span>${label(v.name)}</span></span>
          <span class="tm-bytes">${amount(v)}</span>
          <span class="tm-extra">${exclusive(v)}</span><span class="tm-extra">${modified(v)}</span>
        </button>${button('more', 'more', '更多操作')}
      </div>`).join('') + (filtered.length > limit
      ? `<button class="tm-load" data-act="load">显示更多 · 剩余 ${count(filtered.length - limit)} 项</button>`
      : filtered.length ? '' : empty());
    box.scrollTop = scroll;
  }

  function draw() {
    const chart = $('.tm-chart');
    remainder = [];
    if (mode !== 'map') { chart.replaceChildren(); return; }
    const items = filtered.filter(v => v.size > 0);
    if (!items.length) { chart.innerHTML = empty(); return; }
    const w = chart.clientWidth, h = chart.clientHeight;
    if (!w || !h) return;
    const sum = items.reduce((n, v) => n + v.size, 0);
    const cutoff = items.findIndex((v, i) => i > 0 && (i >= 32 || v.size * w * h / sum < 2400));
    if (cutoff > 0 && items.length > cutoff + 1) {
      remainder = items.splice(cutoff);
      items.push({ name: '其他 ' + count(remainder.length) + ' 项', tone: 'other',
        size: remainder.reduce((n, v) => n + v.size, 0), group: true });
      items.sort((a, b) => b.size - a.size);
    }
    const rects = rectangles(items, w, h);
    chart.innerHTML = items.map((v, i) => {
      const r = rects[i];
      if (r.w < 6 || r.h < 6) return '';
      const percent = 100 * v.size / sum;
      const share = percent < .1 ? '<0.1%' : percent.toFixed(1) + '%';
      const title = label(`${v.name}  ·  ${fmt(v.size)}  ·  ${share}`);
      const roomy = r.h >= 124 && r.w >= 180;
      const normal = r.h >= 72 && r.w >= 106;
      const compact = r.w >= 62 && r.h >= 33;
      const menu = normal && !v.group ? button('more', 'more', '更多操作') : '';
      return `<div class="tm-cell tm-${v.tone} ${roomy ? 'tm-big' : normal ? 'tm-medium' : 'tm-small'}"
        ${v.group ? '' : 'data-key="' + v.key + '"'} style="left:${r.x}px;top:${r.y}px;width:${r.w}px;height:${r.h}px">
        <button class="tm-tile" data-act="${v.group ? 'remainder' : 'enter'}" title="${title}" aria-label="${title}">
          <span class="tm-caption">${(normal && r.w > 142) || (!compact && r.w >= 36 && r.h >= 36) ? icon(v.group ? 'stack' : v.dir ? 'folder' : 'file') : ''}${compact ? `<span>${label(v.name)}</span>` : ''}</span>
          ${normal ? `<b>${fmt(v.size)}</b>` : ''}
          ${roomy ? `<span class="tm-cell-bottom">${v.group ? '查看明细' : '独占 ' + exclusive(v)}<span>${label(share)}</span></span>` : ''}
        </button>${menu}
      </div>`;
    }).join('');
  }

  function footer() {
    const r = snapshot?.root;
    const total = snapshot?.total || 0;
    const n = snapshot?.completed || 0;
    const done = snapshot?.done || error;
    const status = view?.updating ? '正在更新 · 显示上次统计'
      : !done ? `<span class="tm-progress"><i style="width:${total ? 100 * n / total : 0}%"></i></span>统计中 ${n} / ${total}`
      : error || snapshot.error ? '统计未完成'
      : `${count(filtered.length)} 项${total > nodes.length ? ' · 共 ' + count(total) + ' 项，仅列最大项' : ''}${r.errors ? ' · ' + count(r.errors) + ' 项无法读取' : ''}`;
    const stamp = snapshot?.finished && !view?.updating && !snapshot.error
      ? ' · 缓存于 ' + new Date(snapshot.finished * 1000).toLocaleString('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }) : '';
    $('.tm-footer').innerHTML = `<span>${status}${stamp}</span>
      ${subset ? '<button data-act="reset">返回全部项目</button>' : ''}
      ${remainder.length ? `<button data-act="remainder">查看其余 ${count(remainder.length)} 项</button>` : ''}
      <span class="tm-tip">${nodes.some(isPrivate) ? '按需目录点开后统计' : '文件夹可下钻，文件在访达中显示'}</span>`;
  }

  function render(reset = false) {
    hideMenu();
    navigation();
    summary();
    nodes = (snapshot?.root.children || []).map((v, key) => ({ ...v, key, tone: palette[key % palette.length] }));
    const q = $('input').value.trim().toLocaleLowerCase();
    filtered = nodes.filter(v => (!subset || subset.has(v.path)) && (!q || v.path.toLocaleLowerCase().includes(q)));
    rows(reset);
    draw();
    footer();
  }

  function hideMenu() { $('.tm-menu').hidden = true; }
  function showMenu(p, x, y) {
    menuPath = p;
    const menu = $('.tm-menu');
    const item = window.targetAt(p);
    const detail = menu.querySelector('[data-act="target"]');
    detail.hidden = !item;
    detail.innerHTML = icon('info')+(item?.ai ? 'AI 总结' : '查看用途');
    const bounds = page.getBoundingClientRect();
    menu.hidden = false;
    menu.style.left = Math.max(4, Math.min(bounds.width - menu.offsetWidth - 6, x - bounds.left)) + 'px';
    menu.style.top = Math.max(4, Math.min(bounds.height - menu.offsetHeight - 6, y - bounds.top)) + 'px';
    menu.querySelector('button:not([hidden])').focus({ preventScroll: true });
  }

  function clearSearch() { $('input').value = ''; resetSubset(); }
  function resetSubset() { subset = null; limit = 120; render(true); }
  async function reveal(p) {
    try { await window.api('/api/reveal', { path: p }); }
    catch (err) { window.toast(err.message || '访达无法显示此项'); }
  }

  function click(e) {
    const b = e.target.closest('button[data-act]');
    if (!b || b.disabled) return;
    const node = nodes[b.closest('[data-key]')?.dataset.key];
    hideMenu();
    switch (b.dataset.act) {
      case 'refresh': return load(path, true);
      case 'up': return subset ? resetSubset() : load(parentOf(path));
      case 'back': return subset ? resetSubset() : load(history.pop(), false, false);
      case 'crumb': return load(crumbs[Number(b.dataset.index)].path);
      case 'finder': return reveal(path);
      case 'detail': return window.openTarget(path);
      case 'target': return window.openTarget(menuPath);
      case 'enter': return node.dir ? load(node.path) : reveal(node.path);
      case 'reveal': return reveal(menuPath);
      case 'more': {
        const box = b.getBoundingClientRect();
        return showMenu(node.path, box.left, box.bottom);
      }
      case 'clear': return clearSearch();
      case 'reset': return resetSubset();
      case 'load': limit += 200; return rows(false);
      case 'remainder': subset = new Set(remainder.map(v => v.path)); limit = 120; return render(true);
      case 'map': case 'list': mode = b.dataset.act; return render(true);
    }
  }

  function savePosition() {
    if (!view) return;
    Object.assign(view, { mode, limit, subset, query: $('input').value, scroll: $('.tm-rows').scrollTop });
  }

  async function poll(entry, refresh = false) {
    if (entry.pending || !active || view !== entry) return;
    entry.pending = true;
    try {
      const state = await window.api('/api/map', { path: entry.path, ...(refresh ? { confirm: 'refresh' } : {}) });
      if (views.get(entry.path) !== entry) return;
      if (state.done || !entry.updating) entry.data = state;
      if (state.done) entry.updating = false;
      if (!active || view !== entry) return;
      snapshot = entry.data;
      render();
      if (!state.done) timer = setTimeout(() => poll(entry), 1000);
    } catch (err) {
      entry.data = null;
      entry.updating = false;
      if (!active || view !== entry) return;
      error = err.message || '无法统计此目录';
      snapshot = null;
      render();
    } finally {
      entry.pending = false;
    }
  }

  function load(target, refresh = false, remember = true) {
    clearTimeout(timer);
    if (active) savePosition();
    if (target !== path) {
      if (path && remember) history.push(path);
      if (history.length > 100) history.shift();
      path = target;
    }
    const saved = views.get(path);
    if (refresh && saved?.pending) return;
    view = saved || { path, mode, limit: 120, subset: null, query: '', scroll: 0 };
    views.delete(path);
    views.set(path, view);
    if (views.size > 16) views.delete(views.keys().next().value);
    const cached = !refresh && !view.updating && view.data?.done && !view.data.error;
    if (!cached && view.data?.done) {
      view.updating = !view.data.error;
      view.subset = null;
    }
    mode = view.mode;
    limit = view.limit;
    subset = view.subset;
    $('input').value = view.query;
    error = '';
    if (cached && snapshot === view.data) {
      summary();
      footer();
    } else {
      snapshot = view.data;
      render(true);
    }
    $('.tm-rows').scrollTop = view.scroll;
    if (!cached) poll(view, refresh);
  }

  window.kuriMap = {
    open(target) {
      if (!page) mount();
      if (active && (!target || target === path)) return;
      active = true;
      observer.observe($('.tm-chart'));
      load(target || path || window.userHome());
    },
    close() {
      if (active) savePosition();
      active = false;
      view = null;
      clearTimeout(timer);
      observer?.disconnect();
      if (page) hideMenu();
    },
    invalidate() {
      clearTimeout(timer);
      views.clear();
      view = null;
      if (active) load(path);
    },
  };
})();
