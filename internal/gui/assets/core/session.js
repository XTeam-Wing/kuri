import { api } from './api.js';
import { toast } from './dom.js';
import { canForce, validAI } from './targets.js';

// Live bindings shared by views. Only this module replaces the active
// snapshot and reconciles the selection with the authoritative scan IDs.
let state,
  rowsByID = new Map(),
  page = 'auto',
  operation = false;
const selected = new Set();
let poll,
  refreshVersion = 0,
  followingBatch = false;
let onRoute, onSnapshot;

function connectSession(route, snapshot) {
  onRoute = route;
  onSnapshot = snapshot;
}

function switchPage(next, path) {
  if (!state || (next === page && !path)) return;
  const previous = page;
  page = next;
  onRoute(previous, path);
}

function setOperation(busy) {
  operation = busy;
}

const unavailable = () => operation || state.scanning || state.busy;

const cloudBusy = () => !!state?.analyzing;

function userHome() {
  return state?.home || '';
}

function targetAt(path) {
  return state?.items.find(item => item.path === path && item.group !== 'docker');
}

function short(path) {
  return path?.startsWith(userHome() + '/') ? '~' + path.slice(userHome().length) : path;
}

function picked() {
  return [...selected].map(id => rowsByID.get(id)).filter(canForce);
}

async function refresh() {
  clearTimeout(poll);
  const version = ++refreshVersion;
  try {
    const next = await api('/api/state');
    if (version !== refreshVersion) return;
    state = next;
    if (cloudBusy()) followingBatch = true;
    else if (followingBatch) {
      followingBatch = false;
      toast(state.cloudError || '批量总结已完成，共 ' + state.items.filter(validAI).length + ' 项有 AI 摘要');
    }
    rowsByID = new Map(state.items.map(item => [item.id, item]));

    for (const id of selected) if (!canForce(rowsByID.get(id))) selected.delete(id);
    onSnapshot(state);
  } catch (error) {
    if (version === refreshVersion) toast(error.message);
  }
  if (version === refreshVersion && (!state || state.scanning || state.busy || state.analyzing || followingBatch))
    poll = setTimeout(refresh, 850);
}

export {
  cloudBusy,
  connectSession,
  operation,
  page,
  picked,
  refresh,
  rowsByID,
  selected,
  setOperation,
  short,
  state,
  switchPage,
  targetAt,
  unavailable,
  userHome
};
