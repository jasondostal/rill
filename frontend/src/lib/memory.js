// Both REST and the graph store use the complete record ID.
export function memoryHref(id) {
    const key = recordKey(id);
    return '/memories/' + encodeURIComponent(key);
}

// Strip the table prefix and SurrealDB's optional identifier quoting.
export function recordKey(id) {
    return id.slice(id.indexOf(':') + 1).replace(/^`(.*)`$|^⟨(.*)⟩$/, '$1$2');
}

export function entityHref(node) {
    return '/entities/' + encodeURIComponent(node.type) + '/' + encodeURIComponent(recordKey(node.id));
}
