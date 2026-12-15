const canMove = item =>
  item.manualAllowed !== true &&
  item.group !== 'worktree' &&
  item.action === 'trash' &&
  ['low', 'review'].includes(item.risk) &&
  !item.active &&
  ['safe', 'deep', 'manual'].includes(item.profile);

const manualItem = item => item?.manualAllowed === true && item.risk === 'keep' && !item.active;

const readyTree = item => item?.group === 'worktree' && item.treeCheck === 'ready' && item.risk === 'review' && !item.active;

const ignoredTree = item => item?.group === 'worktree' && item.treeCheck === 'ignored' && !item.active;

const hasArtifacts = item =>
  item?.group === 'worktree' &&
  item.branch &&
  item.action === 'reveal' &&
  !item.active &&
  item.artifactCount > 0 &&
  item.artifactBytes > 0 &&
  ['manual', 'blocked'].includes(item.profile);

const projectItem = item => item.group === 'worktree' || (item.group === 'deps' && item.path.endsWith('/node_modules'));

function localUse(item) {
  const info = item.context || {},
    source = item.source || info.source || '目录类型';
  const purpose = item.purpose || info.purpose || '用途待确认';
  const evidence = [source, info.source, info.purpose, purpose].join(' ');
  const unknown = /未能确认|待确认|用途不明|用途不明确|未知|不能确定|未找到可核实/.test(evidence);
  const inferred = projectItem(item) && !unknown && /推断|参考|推测/.test(evidence);
  const marker = unknown ? '待确认' : inferred ? '推测' : '';
  return { source, purpose, marker };
}

function labels(item) {
  if (!projectItem(item) || !item.size) return item.name;
  const { purpose } = localUse(item);
  const project = item.project || (item.group === 'deps' ? item.path.split('/').at(-3) : '');
  return [project, purpose].filter(Boolean).join(' · ');
}

function activityNote(item) {
  const active = item.active || '';
  if (active.includes('其他分支')) return active;
  if (!/近三天|近 72 小时/.test(active)) return active;
  const info = item.context || {},
    age = Math.floor(Date.now() / 1000) - info.lastActive;
  return info.threads > 0 && info.lastActive > 0 && age >= 0 && age < 72 * 3600
    ? active
    : '上次扫描时已受保护。请重新扫描确认会话状态。';
}

const validAI = item => !!(item.ai && item.provider && item.provider !== 'rules' && item.method === 'generated');

const summary = item => (validAI(item) ? item.ai : item.impact || item.reason);

const lineFor = item => summary(item) || item.active;

const fromCodex = item => item.group === 'worktree' && item.origin === 'Codex';
// Manual selections never flow into the unattended recommendation set.

function canForce(item) {
  if (!item?.id) return false;
  if (item.group === 'docker') return /^(未挂载卷|已引用卷|引用未知卷) · /.test(item.name);
  return ['worktree', 'deps', 'cache', 'ai'].includes(item.group) && !!item.path;
}

function uniqueBytes(rows) {
  const paths = new Set(rows.filter(r => r.path && r.group !== 'docker' && r.tag !== 'docker').map(r => r.path));
  return rows.reduce((sum, r) => {
    if (!r.path || r.group === 'docker' || r.tag === 'docker') return sum;
    for (let i = r.path.lastIndexOf('/'); i > 0; i = r.path.lastIndexOf('/', i - 1))
      if (paths.has(r.path.slice(0, i))) return sum;
    return sum + (r.private || 0);
  }, 0);
}

export {
  activityNote,
  canForce,
  canMove,
  fromCodex,
  hasArtifacts,
  ignoredTree,
  labels,
  lineFor,
  localUse,
  manualItem,
  projectItem,
  readyTree,
  summary,
  uniqueBytes,
  validAI
};
