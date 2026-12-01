// A shelf's watering settings in the assign modal's units (minutes, seconds)
// and the values a new assignment starts from. The modal fills every field
// from these, and useUnitState.assign falls back to the same numbers for a
// field a caller leaves out, so the two can never disagree.
export const ASSIGN_DEFAULTS = Object.freeze({
  durMin: 5,          // soak: pump on, minutes
  drainMin: 5,        // drain-back: valve open after the pump stops, minutes
  purgeAfterMin: 60,  // post-drain purge: minutes after the drain
  purgeSec: 60,       // post-drain purge: seconds the valve opens (0 = off)
  minIntervalMin: 240, // cooldown between soaks, minutes
  maxCycles: 4,       // soaks per day
});
