// A private DOM-only session. Any endpoint outside this allowlist, including
// every execution endpoint, fails the test before it can reach a server.
window.addEventListener(
  'error',
  event => {
    window.testResult = 'error: ' + (event.error?.stack || event.message || event.target?.src);
  },
  true
);
window.addEventListener('unhandledrejection', event => {
  window.testResult = 'rejected: ' + event.reason;
});
Object.defineProperty(window, 'sessionStorage', { value: { getItem: () => '' } });

(() => {
  const home = '/Users/demo';
  const now = Math.floor(Date.now() / 1000);
  const cache = {
    id: 'cache',
    group: 'cache',
    icon: 'go',
    name: 'Go 构建缓存',
    path: home + '/Library/Caches/go-build',
    size: 820e6,
    private: 820e6,
    modified: now - 2000000,
    reason: '编译中间文件',
    impact: '需要重新编译。',
    risk: 'low',
    action: 'trash',
    profile: 'safe'
  };
  const tree = {
    id: 'tree',
    group: 'worktree',
    icon: 'git',
    name: '搜索页布局优化',
    path: home + '/.codex/worktrees/7b82/lighthouse',
    origin: 'Codex',
    project: 'lighthouse',
    size: 1.92e9,
    private: 1.92e9,
    modified: now - 1400000,
    branch: 'feature/search-panel',
    purpose: '搜索页布局优化',
    reason: '有 16 个 Git 忽略项。',
    treeCheck: 'ignored',
    ignored: 16,
    changed: 0,
    untracked: 0,
    profile: 'blocked',
    action: 'reveal',
    risk: 'keep'
  };
  const disk = {
    id: 'disk',
    group: 'docker',
    icon: 'docker',
    name: 'Kiri 虚拟磁盘 · 宿主',
    path: home + '/Library/Application Support/Kiri/vm/data.img',
    size: 28e9,
    private: 23e9,
    profile: 'blocked',
    action: 'reveal',
    risk: 'keep'
  };
  const rows = [
    { ...cache, id: 'pick-cache', itemID: cache.id, kind: 'cache', tag: 'cache' },
    {
      id: 'pick-file',
      itemID: 'project',
      kind: 'artifact',
      tag: '压缩包',
      name: 'bundle.zip',
      owner: 'demo',
      path: home + '/Code/demo/.local/bundle.zip',
      size: 380e6,
      private: 380e6,
      modified: now - 3000000,
      impact: '请核对备份。'
    },
    { ...tree, id: 'view-tree', itemID: tree.id, kind: 'protected', tag: 'worktree', force: true },
    { ...disk, id: 'view-disk', itemID: disk.id, kind: 'protected', tag: 'docker' }
  ];
  const calls = (window.testCalls = []);
  const inventory = { area: 'temp', id: 'logs', title: '临时日志', count: 1, eligible: 1, size: 1e6, private: 1e6 };
  let ticket = 0;

  function respond(route, body) {
    switch (route) {
      case '/api/state':
        return {
          home,
          items: [tree, cache, disk],
          history: [],
          started: now - 40,
          finished: now,
          capacity: 500e9,
          free: 101e9,
          scanning: false,
          busy: false,
          analyzing: false
        };
      case '/api/providers':
        return [{ name: '火山方舟', id: 'ark', protocol: 'chat', baseURL: 'https://example.invalid/v1' }];
      case '/api/provider/preferences':
        if ('key' in body) throw Error('secret in preferences');
        return {};
      case '/api/provider/models':
        return { models: [{ id: 'example' }] };
      case '/api/organize':
        return { groups: [inventory], finished: now, scanning: false };
      case '/api/organize/group':
        return { ticket: 'group', items: [{ ...inventory, id: 'log', name: 'test.log', path: '/tmp/demo/test.log' }] };
      case '/api/recovery':
        return { present: 0, other: 0, entries: [] };
      case '/api/map':
        return { done: true, finished: now, root: { path: body.path, name: 'demo', children: [cache] } };
      case '/api/auto/plan':
        ticket++;
        return { rows, ticket: 'test-' + ticket, expires: now + 1200, priority: 0, total: 4 };
      case '/api/auto/assess':
        return {
          completed: 4,
          total: 4,
          updates: rows.map(r => ({ id: r.id, provider: 'ark', ai: '合成说明。', selected: false }))
        };
      case '/api/force/plan': {
        if (body.ids?.length !== 1 || body.ids[0] !== tree.id) throw Error('unexpected force selection');
        const regular = body.autoIDs || [];
        if (regular.length && body.confirm !== 'test-' + ticket) throw Error('wrong plan ticket');
        const autoItems = rows.filter(r => regular.includes(r.id) && r.kind !== 'protected');
        if (autoItems.length !== regular.length) throw Error('unrecognized regular selection');
        return { ticket: 'read-only', items: [tree], skipped: [], autoItems };
      }
      default:
        throw Error('unexpected request: ' + route);
    }
  }

  window.fetch = async (route, options = {}) => {
    calls.push(route);
    try {
      const result = respond(route, JSON.parse(options.body || '{}'));
      return { ok: true, status: 200, json: async () => structuredClone(result) };
    } catch (error) {
      window.testResult = error.message;
      throw error;
    }
  };
})();
