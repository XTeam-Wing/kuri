import { size } from '../core/format.js';

const categories = [
  ['cache', '应用缓存', 'M3 7 12 2.5 21 7 12 11.5ZM3 12l9 4.5 9-4.5M3 17l9 4.5 9-4.5'],
  [
    'ai',
    'AI 工具',
    'M10 3C11 9 12 10 18 11 12 12 11 13 10 20 9 13 8 12 2 11 8 10 9 9 10 3ZM19 2v5m-2.5-2.5h5M19 16v4m-2-2h4'
  ],
  ['worktree', '工作树', 'M6 3v12m0 0c1-7 12-1 12-7M9 18a3 3 0 1 1-6 0 3 3 0 0 1 6 0ZM21 5a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z'],
  ['deps', '项目依赖', 'M12 2 21 7v10l-9 5-9-5V7ZM3 7l9 5 9-5M12 12v10M7.5 4.5l9 5v3'],
  ['docker', '容器资源', 'M3 3.5h18v7H3zM3 13.5h18v7H3zM6.5 7h.1M6.5 17h.1M11 7h6.5M11 17h6.5'],
  ['temp', '临时文件', 'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0ZM12 7v5l3.5 2']
];
const number = new Intl.NumberFormat('zh-CN');

const bytes = value => (Number.isFinite(value) && value >= 0 ? value : 0);
let view,
  serial = 0;

function measures(snapshot, plan) {
  const groups = new Map(categories.map(([key]) => [key, { count: 0, amount: 0 }]));
  const current = snapshot?.scanning && Array.isArray(snapshot.scanItems);
  const items = (current ? snapshot.scanItems : snapshot?.items) || [];
  for (const item of items) {
    const row = groups.get(item.group);
    if (!row) continue;
    row.count++;
    // Engine rows can overlap each other and the host image. Keep the
    // number of results, but compare only measured host allocations.
    if (item.group === 'docker') {
      if (item.host === true || item.path?.endsWith('/vm/data.img')) {
        row.host = true;
        row.amount = bytes(item.size);
      }
    } else row.amount += bytes(item.size);
  }
  const temp = groups.get('temp');
  if (plan?.tempGroups?.length || (Array.isArray(plan?.tempGroups) && plan.stage === 'verify')) {
    for (const g of plan.tempGroups) {
      if (g.area && g.area !== 'temp') continue;
      temp.count += bytes(g.count);
      temp.amount += bytes(g.size);
    }
    temp.known = true;
  } else if (Array.isArray(plan?.rows) && plan.phase === 'analyzing') {
    for (const r of plan.rows) {
      if (r.kind !== 'temp' && !(r.kind === 'protected' && r.id?.startsWith('temp-'))) continue;
      temp.count++;
      temp.amount += bytes(r.size);
    }
    temp.partial = true;
  }
  return groups;
}

function mount(host) {
  const id = 'kaGradient' + ++serial;
  const root = document.createElement('div');
  root.className = 'ka-grid';
  root.innerHTML = `
  <section class="ka-card ka-categories" aria-label="扫描动态">
   <div class="ka-heading"><h2>扫描动态</h2><span>项目数</span><span title="各分类分别统计，可能存在重叠，不能相加">占用空间</span></div>
   <div class="ka-list" role="list">${categories
     .map(
       ([key, title, d]) => `
    <div class="ka-row ka-${key}" role="listitem">
     <span class="ka-name"><span class="ka-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linejoin="round" stroke-linecap="round" aria-hidden="true"><path d="${d}"/></svg></span>${title}</span>
     <span class="ka-count"></span>
     <span class="ka-track" aria-hidden="true"><span></span></span>
     <strong class="ka-amount"></strong>
    </div>`
     )
     .join('')}
   </div>
  </section>
  <section class="ka-card ka-storage" aria-label="磁盘空间">
   <h2>磁盘空间</h2>
   <div class="ka-meter">
    <svg viewBox="0 0 240 176" aria-hidden="true" fill="none">
     <defs><linearGradient id="${id}"><stop stop-color="#ffbe77"/><stop offset=".48" stop-color="#fc847c"/><stop offset="1" stop-color="#c49cff"/></linearGradient></defs>
     <g stroke-width="16" stroke-linecap="round">
      <path d="M20 164A109 109 0 1 1 220 164" stroke="#343441"/>
      <path d="M20 164A109 109 0 1 1 220 164" class="ka-filled" stroke="url(#${id})"/>
     </g>
     <text x="120" y="118" text-anchor="middle" class="ka-used"></text>
     <text x="120" y="145" text-anchor="middle" class="ka-label"></text>
    </svg>
   </div>
   <div class="ka-values"><div>总容量<strong></strong></div><div>剩余空间<strong></strong></div></div>
  </section>`;
  host.replaceChildren(root);
  const arc = root.querySelector('.ka-filled');
  // The arc is the long segment of a radius-109 circle with a 200-unit
  // chord. Its length doesn't depend on layout, even in a hidden tab.
  const length = 218 * (Math.PI - Math.asin(100 / 109));
  arc.style.strokeDasharray = length + ' ' + length;
  arc.style.strokeDashoffset = length;
  return {
    root,
    rows: [...root.querySelectorAll('.ka-row')],
    arc,
    length,
    meter: root.querySelector('.ka-meter'),
    used: root.querySelector('.ka-used'),
    label: root.querySelector('.ka-label'),
    values: root.querySelectorAll('.ka-values strong')
  };
}

function set(node, text) {
  if (node.textContent !== text) node.textContent = text;
}

function render(host, snapshot, plan) {
  if (!host) return;
  if (!view || view.root.parentNode !== host) {
    stop();
    view = mount(host);
  }
  view.root.classList.toggle('ka-stopped', document.hidden);
  const groups = measures(snapshot, plan);
  const hasScan = Array.isArray(snapshot?.items) || Array.isArray(snapshot?.scanItems);
  const largest = Math.max(1, ...Array.from(groups.values(), g => g.amount));
  view.rows.forEach((el, i) => {
    const [key] = categories[i],
      g = groups.get(key);
    const pending = !g.count && (key === 'temp' ? !g.known && !g.partial : !hasScan || snapshot.scanning);
    const engine = key === 'docker' && g.count > 0 && !g.host;
    el.classList.toggle('ka-pending', pending);
    el.classList.toggle('ka-idle', !g.count);
    el.classList.toggle('ka-positive', g.amount > 0);
    el.title =
      key === 'docker'
        ? '项目数含容器引擎统计，空间只计宿主虚拟磁盘的实际占用。'
        : g.partial
          ? '仅统计进入审核清单的临时项。'
          : '';
    set(el.querySelector('.ka-count'), pending ? '—' : number.format(g.count));
    set(el.querySelector('.ka-amount'), pending || engine ? '—' : size(g.amount));
    el.querySelector('.ka-track span').style.width = (g.amount / largest) * 100 + '%';
  });
  const capacity = bytes(snapshot?.capacity),
    free = snapshot?.free;
  const known = capacity > 0 && Number.isFinite(free) && free >= 0 && free <= capacity;
  const used = known ? 1 - free / capacity : 0;
  view.arc.style.strokeDashoffset = view.length * (1 - used);
  view.arc.style.opacity = used ? 1 : 0;
  const percent = known ? Math.round(used * 100) + '%' : '—';
  set(view.used, percent);
  set(view.label, known ? '已使用' : hasScan ? '暂无数据' : '读取中');
  view.meter.setAttribute('role', 'img');
  view.meter.setAttribute('aria-label', known ? '已使用 ' + percent : '磁盘用量未知');
  set(view.values[0], capacity ? size(capacity) : '—');
  set(view.values[1], known ? size(free) : '—');
}

function stop() {
  view?.root.classList.add('ka-stopped');
}
const kuriActivity = { render, stop };

export { kuriActivity };
