// The status words a shelf and the rack can carry. adapter.js assigns them and
// every surface compares against these names; the colours for each live in
// design/vocabulary.js (STATUS, RACK_STATUS), and a test checks every name here has
// an entry there.

export const SHELF = Object.freeze({
  HEALTHY: 'Healthy',
  MONITORING: 'Monitoring',
  WATERING: 'Watering',
  DRAINING: 'Draining',
  QUEUED: 'Queued',
  DRY: 'Dry',
  SENSOR_FAULT: 'Sensor Fault',
  INACTIVE: 'Inactive',
  MAINTENANCE: 'Maintenance',
  DISABLED: 'Disabled',
  LOCKED_OUT: 'Locked Out',
  // Display-only: a bay with no assignment, as the rack faces label it.
  VACANT: 'Vacant',
});

export const RACK = Object.freeze({
  OPERATIONAL: 'Operational',
  WATERING: 'Watering',
  DRAINING: 'Draining',
  FAULT: 'Fault',
  MAINTENANCE: 'Maintenance',
  LOCKED_OUT: 'Locked Out',
});

// A shelf (or the rack) mid-cycle: the pump is filling or the tray is draining.
export const isCycling = (status) => status === SHELF.WATERING || status === SHELF.DRAINING;
