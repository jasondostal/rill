// SVG labels share space with nodes, other labels and the edge of the map.
// Measure in the viewer's actual font. Wide names can otherwise cover verbs.
export function mapLabels(element) {
  const context = document.createElement('canvas').getContext('2d');
  const family = getComputedStyle(element).fontFamily;
  return function fit(text, max, size, weight, suffix = '') {
    if (context) context.font = weight + ' ' + size + 'px ' + family;
    const width = value => Math.ceil(context ? context.measureText(value).width : value.length * size);
    const full = text + suffix;
    if (width(full) <= max) return { text:full, w:width(full) };
    const chars = Array.from(text);
    let lo = 0, hi = Math.min(chars.length, Math.ceil(max));
    const shorten = n => chars.slice(0,n).join('').trimEnd() + '…' + suffix;
    while (lo < hi) {
      const mid = Math.ceil((lo + hi) / 2);
      if (width(shorten(mid)) <= max) lo = mid;
      else hi = mid - 1;
    }
    return { text:shorten(lo), w:width(shorten(lo)) };
  };
}

// Reserve the nodes and their labels first. Move each verb along its own
// line to find the most legible fit. No fit leaves a clickable marker.
export function neighborhoodLabels(points, center, width, height, radius, leaf, compact, fit) {
  if (!width || !height || !fit) return { hub:'', points:[] };
  const half = width/2;
  const occupied = [{ x:0, y:0, r:radius }, ...points.map(p=>({ x:p.x, y:p.y, r:leaf }))];
  function room(x,y,h) {
    let space = half - Math.abs(x) - 6;
    for (const box of occupied) {
      const dy = Math.max(0,Math.abs(y-box.y)-h/2);
      if (box.r) {
        // A diagonal edge can use the empty corners around a circular node.
        if (dy < box.r+5) space = Math.min(space, Math.abs(x-box.x)-Math.sqrt((box.r+5)**2-dy**2));
      } else if (dy < box.h/2+5) {
        space = Math.min(space, Math.abs(x-box.x)-box.w/2-5);
      }
    }
    return 2*space;
  }
  const hub = fit(center.name, Math.min(228, width*.42), compact?13:15, 680);
  occupied.push({ x:0, y:radius+18, w:hub.w, h:17 });
  const labeled = points.map(p=>{
    const dy = p.y < 1 ? -leaf-10 : leaf+18;
    const y = p.y + dy - 4;
    const name = fit(p.node.name, Math.max(14, Math.min(compact?108:166, room(p.x,y,15))), compact?11:12, 550);
    occupied.push({ x:p.x, y, w:name.w, h:15 });
    return { ...p, name:name.text, dy };
  });
  for (const p of labeled) {
    const verb = p.e.predicate.replaceAll('_',' ');
    const extra = p.edges.length>1 ? ' +'+(p.edges.length-1) : '';
    let best;
    // Keep the line inside the 20 px tag. On a narrow screen a small
    // vertical offset can preserve a whole verb beside the hub label.
    position: for (const shift of [0,-7,7]) {
      for (const t of [p.t,.54,.62,.46,.67,.4,.74]) {
        const x = p.x*t, y = p.y*t+shift;
        const space = Math.min(compact?74:138,room(x,y,20)-14);
        if (space < 23 || space <= best?.space) continue;
        const label = fit(verb,space,11,450,extra);
        if (label.w > space || label.text.startsWith('…')) continue;
        best = { x,y,space,w:label.w+14,h:20,text:label.text };
        if (label.text === verb+extra) break position;
      }
    }
    if (best) {
      p.tag = best;
      occupied.push(best);
    }
  }
  return { hub:hub.text, points:labeled };
}
