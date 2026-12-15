const fmt = n => Number(n.toFixed(2)).toLocaleString('en-US', { maximumFractionDigits: 2 });

const sum = (list, key) => list.reduce((total, item) => total + item[key], 0);

function when(item) {
  if (!(item.modified > 0)) return '—';
  const day = date => Date.UTC(date.getFullYear(), date.getMonth(), date.getDate());
  const age = (day(new Date()) - day(new Date(item.modified * 1000))) / 86400000;
  return age < 0 ? dateTime(item.modified) : age === 0 ? '今天' : age === 1 ? '昨天' : age + ' 天前';
}

const dateTime = seconds =>
  new Date(seconds * 1000).toLocaleString('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false
  });

function esc(str) {
  return String(str ?? '').replace(
    /[&<>"']/g,
    ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[ch]
  );
}

function size(n) {
  if (!n) return '0 B';
  const power = Math.max(0, Math.min(4, Math.floor(Math.log(n) / Math.log(1000))));
  return fmt(n / 1000 ** power) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB'][power];
}

export { dateTime, esc, fmt, size, sum, when };
