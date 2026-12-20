import { select, zoom, zoomIdentity } from 'd3';

// The same screen-space transform drives SVG neighborhoods and the large map.
// At 1× a vertical swipe can scroll past the map on a phone.
export function viewport(element, onchange) {
  const surface = select(element);
  let k = 1;
  const behavior = zoom().scaleExtent([.5, 10]).clickDistance(6)
    .filter(event => {
      if (event.type === 'wheel') return event.ctrlKey || event.metaKey || document.activeElement === element;
      if (event.type === 'touchstart') return event.touches.length > 1 || k > 1;
      return event.button === 0 && !event.target.closest('[data-node]');
    })
    .on('zoom', ({ transform }) => {
      k = transform.k;
      element.style.touchAction = k > 1 ? 'none' : 'pan-y';
      onchange(transform);
    });
  surface.call(behavior).on('dblclick.zoom', null);
  return {
    change(factor) {
      if (factor === 1) surface.call(behavior.transform, zoomIdentity);
      else surface.call(behavior.scaleBy, factor);
    },
    destroy() { surface.on('.zoom', null); }
  };
}
