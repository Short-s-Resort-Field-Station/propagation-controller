// A shelf's display name from the store's shelves list ([{ key, name }]), or
// '' for a key that is not on the rack.
export const shelfNamer = (shelves) => (key) => (shelves.find((s) => s.key === key) || {}).name || '';
