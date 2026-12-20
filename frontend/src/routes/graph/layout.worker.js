import { forceCenter, forceCollide, forceLink, forceManyBody, forceSimulation, forceX, forceY } from 'd3';

// Run the force calculation off the main thread, once per topology. Only
// integer endpoints and radii cross the worker boundary. No names or text.
self.onmessage = event => {
  const { radii, links } = event.data;
  const nodes = radii.map(r => ({r}));
  const simulation = forceSimulation(nodes).stop()
    .force('links', forceLink(links).distance(d => 22 + d.source.r + d.target.r).strength(.48))
    .force('charge', forceManyBody().strength(-48).distanceMax(280))
    .force('center', forceCenter(0,0))
    .force('x', forceX().strength(.045))
    .force('y', forceY().strength(.07))
    .force('collide', forceCollide(d=>d.r+3.8).iterations(2));
  simulation.tick(115);
  self.postMessage(nodes.map(n=>[n.x,n.y]));
};
