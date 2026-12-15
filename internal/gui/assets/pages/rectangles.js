// Squarified treemap. Pick rows in descending area order along the short
// side, stopping when the worst aspect ratio would get worse. Gaps are
// applied after subdivision and never change the weight of later items.

function rectangles(items, width, height) {
  const sum = items.reduce((n, v) => n + v.size, 0);
  if (!sum || width <= 0 || height <= 0) return [];
  const area = items.map(v => (v.size * width * height) / sum);
  const result = [];
  let x = 0,
    y = 0,
    start = 0;
  while (start < area.length) {
    const vertical = width > height;
    const side = Math.min(width, height);
    let best = Infinity,
      row = 0,
      end = start;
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
      result.push(vertical ? { x, y: y + offset, w: depth, h: span } : { x: x + offset, y, w: span, h: depth });
      offset += span;
    }
    if (vertical) {
      x += depth;
      width -= depth;
    } else {
      y += depth;
      height -= depth;
    }
    start = end;
  }
  return result;
}

export { rectangles };
