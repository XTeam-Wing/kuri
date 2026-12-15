const paths = {
  spark: 'M10 3q0 8-8 9 8 1 8 9 1-8 8-9-7-1-8-9Z M19 2v6M16 5h6',
  wand: 'm4 20-1-1L15 7l2 2L5 21z M12 10l2 2 M5 3v5M2.5 5.5h5 M19 13v6m-3-3h6M19 2v3m-1.5-1.5h3',
  map: 'M4 3h16q1 0 1 1v16q0 1-1 1H4q-1 0-1-1V4q0-1 1-1ZM12 3v18m0-10h9',
  clock: 'M3 12a9 9 0 1 0 2.7-6.4L3 8M3 3v5h5M12 7v5l3.5 2.5',
  refresh: 'M20 10a8.3 8.3 0 0 0-14-4L3 9m0-6v6h6m-5 5a8.3 8.3 0 0 0 14 4l3-3m0 6v-6h-6',
  settings:
    'm10 3 .5-1h3l1 2.5 2.2.9L19 4.3l2 2-1.1 2.4.9 2.1L23 12v2l-2.2.8-.9 2.2 1 2-2 2-2.3-1-2.1.9-.8 2.1h-3.4l-.8-2.1-2.1-.9-2.3 1-2-2 1-2-.9-2.2L1 14v-2l2.2-1.2.9-2.1L3 6.3l2-2 2.3 1.1 2.2-.9Z M15.7 12.5a3.7 3.7 0 1 1-7.4 0 3.7 3.7 0 1 1 7.4 0',
  disk: 'M3 13l2-8h14l2 8M4 13h16q2 0 2 2v3q0 2-2 2H4q-2 0-2-2v-3q0-2 2-2ZM6 16.5h.1m3 0h.1',
  diagonal: 'M6 18 18 6M7 6h11v11',
  info: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0M12 11v5m0-9h.01',
  search: 'M17 10.5a6.5 6.5 0 1 1-13 0 6.5 6.5 0 1 1 13 0M15 15l6 6',
  sort: 'M7 3v18m-4-4 4 4 4-4M17 21V3m-4 4 4-4 4 4',
  down: 'm6 9 6 6 6-6',
  next: 'm9 6 6 6-6 6',
  check: 'M4 12l5 5L20 6',
  minus: 'M5 12h14',
  close: 'M6 6l12 12M6 18 18 6',
  trash: 'M3 6h18M9 3h6M5 6l1 15h12l1-15M10 10v7m4-7v7',
  folder: 'M2 7V5q0-1 1-1h6l2 2h10q1 0 1 1v12q0 1-1 1H3q-1 0-1-1ZM2 9h20',
  guard: 'M3.5 5 12 2l8.5 3v6q0 7-8.5 11-8.5-4-8.5-11ZM8 12l3 3 5-6',
  git: 'M6 3v10M6 16v-1q0-4 5-4h2q5 0 5-4M9 18a3 3 0 1 1-6 0 3 3 0 1 1 6 0M21 5a3 3 0 1 1-6 0 3 3 0 1 1 6 0',
  package: 'm12 2 9 5v10l-9 5-9-5V7ZM3 7l9 5 9-5m-9 5v10M7.5 4.5l9 5',
  cache: 'M2 7l10-5 10 5-10 5ZM2 12l10 5 10-5M2 17l10 5 10-5',
  terminal: 'm5 5 7 7-7 7m7 0h8',
  x: 'M5 5h14v14H5z',
  archive: 'M3 5h18v4H3zm2 4v11h14V9M10 13h4',
  eye: 'M2 12Q12-3 22 12 12 27 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0'
};

function ico(name) {
  return (
    '<svg aria-hidden="true" viewBox="0 0 24 24" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" fill="none"><path d="' +
    (paths[name] || paths.cache) +
    '"/></svg>'
  );
}

function appIcon(key) {
  const brands = {
    go: '<b class="gomark">GO</b>',
    npm: '<b class="npmmark">npm</b>',
    pnpm: '<span class="pnpm">' + '<b></b>'.repeat(9) + '</span>',
    gemini:
      '<svg viewBox="0 0 24 24"><path fill="currentColor" d="M0 12Q11 11 12 0q1 11 12 12Q13 13 12 24 11 13 0 12Z"/></svg>',
    docker:
      '<svg viewBox="0 0 26 24" fill="currentColor"><path d="M1 12h19c0-3 1-4 2-5 1 1 2 2 2 4l2 .5q-1 3-5 3Q18 22 8 21q-6-1-7-9M3 8h3v3H3zm4 0h3v3H7zm4 0h3v3h-3zm4 0h3v3h-3zM7 4h3v3H7zm4 0h3v3h-3z"/></svg>',
    codex:
      '<svg viewBox="0 0 28 28" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20C0 17 2 10 6 10 7 2 20 1 22 10 29 12 27 22 21 22L8 23"/><path d="m8 11 4 4-4 4m7-1h5"/></svg>',
    minimax:
      '<svg viewBox="0 0 26 24" fill="none" stroke="currentColor" stroke-linecap="round" stroke-width="3"><path d="M2 17V9m5 7V5m5 13V8m5 9V3m5 14V7"/></svg>'
  };
  return '<span class="appicon ' + key + '">' + (brands[key] || ico(key)) + '</span>';
}

export { appIcon, ico };
