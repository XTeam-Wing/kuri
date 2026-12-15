const auth = location.hash.slice(1) || sessionStorage.getItem('session');
if (auth) {
  sessionStorage.setItem('session', auth);
  history.replaceState(null, '', location.pathname);
}

// Mutations invalidate all views sharing the affected disk snapshot.
let onMutation;

function onDiskChange(callback) {
  onMutation = callback;
}

async function api(route, body, signal) {
  const res = await fetch(route, {
    method: body ? 'POST' : 'GET',
    headers: { 'Content-Type': 'application/json', 'X-Kuri': auth },
    body: body ? JSON.stringify(body) : undefined,
    cache: 'no-store',
    signal
  });
  if (res.status === 404) throw Error('会话已失效，请重启栗子');
  const data = await res.json();
  if (!res.ok) throw Error(data.error || '请求失败');
  if (
    [
      '/api/scan',
      '/api/trash',
      '/api/tree/move',
      '/api/manual/move',
      '/api/organize/move',
      '/api/organize/manual',
      '/api/artifacts/move',
      '/api/force/delete',
      '/api/auto/delete'
    ].includes(route)
  ) {
    onMutation();
  }
  return data;
}

export { api, onDiskChange };
