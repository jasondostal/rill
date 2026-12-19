// Both REST and the graph store use the complete record ID.
export function memoryHref(id) {
    const key = id.replace(/^memory:`?/, '').replace(/`$/, '');
    return '/memories/' + encodeURIComponent(key);
}
