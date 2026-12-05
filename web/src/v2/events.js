// What the rack did, in plain words. One function turns a row of the unit's
// event log into a sentence a grower can read at a glance; the raw message,
// type and actor stay available behind "details".
//
// Rows come from GET /events: { level, event_type, message, details_json,
// actor, occurred_at } (the live stream sends `details` as an object).
// Unknown types fall back to the daemon's own message, tidied, so nothing is
// ever hidden. A control action names the person who asked in details.user
// (signed-in readers only; the public feed drops it).
import { eventUser } from '../live/adapter.js';

const shelfOf = (z) => {
  const m = /zone_(\d+)/.exec(String(z || ''));
  return m ? 'Shelf ' + String(Number(m[1])).padStart(2, '0') : '';
};

const parseDetails = (e) => {
  if (e && e.details && typeof e.details === 'object') return e.details;
  if (!e || e.details_json == null) return {};
  if (typeof e.details_json === 'object') return e.details_json;
  try { return JSON.parse(e.details_json) || {}; } catch { return {}; }
};

const ACTORS = {
  manual_web: 'from the website',
  manual_touch: 'from the rack screen',
  api: '',
  system: '',
  startup: '',
  safety_supervisor: '',
  camera: '',
};
// Who did it, as a short phrase ("" when it was the controller itself).
export function actorPhrase(actor) {
  if (!actor) return '';
  if (actor in ACTORS) return ACTORS[actor];
  if (actor === 'operator') return 'by an operator';
  return 'by ' + actor;
}

const LOCKOUTS = {
  reservoir_low: 'the reservoir is low',
  reservoir_sensor_offline: 'the reservoir sensor is not reporting',
  pump_max_runtime: 'the pump ran past its time limit',
  pump_no_flow: 'the pump ran and the reservoir did not go down',
  relay_controller_offline: 'the relay controller is out of reach',
};
export const lockoutWords = (key) => LOCKOUTS[key] || String(key || 'a safety condition').replace(/_/g, ' ');

const tidy = (msg) => {
  const s = String(msg || '').replace(/zone_(\d+)/g, (_, n) => 'Shelf ' + String(Number(n)).padStart(2, '0'))
    .replace(/_/g, ' ').replace(/\s+[—–]\s+/g, ': ').trim();
  if (!s) return 'Something happened.';
  const t = s.charAt(0).toUpperCase() + s.slice(1);
  return /[.!?]$/.test(t) ? t : t + '.';
};

// Words for one cycle result (irrigation_cycle_<result>).
const RESULTS = {
  complete: (s) => `${s || 'A shelf'} finished its soak and drained back.`,
  failed: (s) => `${s || 'A shelf'}'s soak failed. Worth a look.`,
  aborted: (s) => `${s || 'A shelf'}'s soak was stopped early.`,
  stopped: (s) => `${s || 'A shelf'}'s soak was stopped.`,
  locked_out: (s) => `${s || 'A shelf'} could not water: a safety lockout is on.`,
  skipped: (s) => `${s || 'A shelf'}'s soak was skipped.`,
  interrupted: (s) => `${s || 'A shelf'}'s soak was cut off by a restart.`,
};

// describeEvent → { text, tone: 'ok'|'warn'|'bad'|'info', shelf }
export function describeEvent(e) {
  if (!e) return { text: '', tone: 'info', shelf: '' };
  const type = String(e.event_type || '');
  const d = parseDetails(e);
  const shelf = shelfOf(d.zone || d.zone_key) || shelfOf(e.message);
  // The person who asked, then the screen they used: "by maria from the website".
  const user = eventUser(e);
  const where = actorPhrase(e.actor);
  const who = user ? ['by ' + user, where.startsWith('from ') ? where : ''].filter(Boolean).join(' ') : where;
  const by = who ? ' ' + who : '';
  const levelTone = e.level === 'error' ? 'bad' : e.level === 'warning' || e.level === 'warn' ? 'warn' : 'info';
  const say = (text, tone = levelTone) => ({ text, tone, shelf });

  // Lights and fans share one scheduler; the type carries which.
  const lf = /^(lighting|fans)_(.+)$/.exec(type);
  if (lf) {
    const what = lf[1] === 'lighting' ? 'Lights' : 'Fans';
    const rest = lf[2];
    const mode = /forced (on|off)/.exec(e.message || '');
    if (rest === 'override') return say(`${what} switched ${mode ? mode[1] : 'by hand'}${by}. They go back to the schedule on their own.`, 'info');
    if (rest === 'override_cleared') return say(`${what} went back to their schedule${by}.`, 'ok');
    if (rest === 'override_expired') return say(`${what} went back to their schedule after a hold by hand.`, 'ok');
    if (rest === 'override_restored') return say(`${what} kept their hold by hand through a restart.`, 'info');
    if (rest === 'schedule_updated') return say(`${what} schedule changed${by}.`, 'info');
    if (rest === 'command_failed') return say(`${what} relay did not answer a command. Worth a look.`, 'bad');
  }

  if (type.startsWith('irrigation_cycle_')) {
    const r = type.slice('irrigation_cycle_'.length);
    if (r === 'started') return say(`${shelf || 'A shelf'} started a soak${by}.`, 'ok');
    const f = RESULTS[r];
    if (f) return say(f(shelf), r === 'complete' ? 'ok' : r === 'failed' ? 'bad' : 'warn');
  }

  switch (type) {
    case 'moisture_trigger': return say(`${shelf || 'A shelf'} dried below its low mark, so it asked for a soak.`, 'ok');
    case 'moisture_trigger_blocked': return say(`${shelf || 'A shelf'} wanted water but had to wait: ${tidy(e.message).replace(/\.$/, '').toLowerCase()}.`, 'warn');
    case 'irrigation_moisture_target': return say(`${shelf || 'A shelf'} reached its moisture target.`, 'ok');
    case 'irrigation_queued': return say(`${shelf || 'A shelf'} is waiting its turn for the pump.`, 'info');
    case 'irrigation_dequeued': return say(`${shelf || 'A shelf'} was taken out of the queue${by}.`, 'info');
    case 'irrigation_purge_scheduled': {
      const m = d.delay_seconds ? Math.round(d.delay_seconds / 60) : null;
      return say(`${shelf || 'A shelf'} will purge its tray${m != null ? ` in ${m} min` : ''}.`, 'info');
    }
    case 'irrigation_purge_cancelled': return say(`${shelf || 'A shelf'}'s tray purge was called off.`, 'info');
    case 'irrigation_purge_skipped': return say(`${shelf || 'A shelf'}'s tray purge was skipped.`, 'warn');
    case 'irrigation_drain_cut_short': return say(`${shelf || 'A shelf'}'s drain was cut short.`, 'warn');
    case 'irrigation_abort_draining': return say(`${shelf || 'A shelf'}'s soak was stopped; the tray is draining back.`, 'warn');
    case 'irrigation_abort_no_drain': return say(`${shelf || 'A shelf'}'s soak was stopped before it could drain. Check the tray.`, 'bad');
    case 'irrigation_stop_all': return say(`All watering stopped and the queue was cleared${by}.`, 'warn');
    case 'irrigation_cycles_interrupted': return say('A restart cut off a soak in progress.', 'warn');
    case 'irrigation_recovery_drain': return say(`${shelf || 'A shelf'} drained its tray after a restart.`, 'info');
    case 'irrigation_recovery_drain_skipped': return say(`${shelf || 'A shelf'} could not drain after a restart. Check the tray.`, 'warn');
    case 'irrigation_relay_off_failed': return say('A watering relay did not switch off when told. Worth a look.', 'bad');
    case 'automation_enabled': return say(`Automatic watering turned on${by}.`, 'ok');
    case 'automation_disabled': return say(`Automatic watering turned off${by}. Shelves only water when someone presses Water now.`, 'warn');
    case 'maintenance_entered': return say(`Maintenance mode on${by}. Automatic watering is paused.`, 'warn');
    case 'maintenance_exited': return say(`Maintenance mode off${by}. Automatic watering is back.`, 'ok');
    case 'emergency_stop': return say(`Emergency stop${by}. Pump, valves and lights are held off.`, 'bad');
    case 'emergency_stop_reset': return say(`Safety reset${by}. The rack can run again.`, 'ok');
    case 'emergency_stop_restored': return say('The emergency stop was still on after a restart.', 'bad');
    case 'safety_lockout': return say(`Watering locked out: ${lockoutWords(d.lockout)}.`, 'bad');
    case 'safety_lockout_cleared': return say(/condition resolved/.test(e.message || '')
      ? `Lockout cleared by itself: ${lockoutWords(d.lockout)} is no longer true.`
      : `Lockout cleared${by} (${lockoutWords(d.lockout || (/lockout (\S+)/.exec(e.message || '') || [])[1])}).`, 'ok');
    case 'safety_lockouts_restored': return say('Safety lockouts were still on after a restart.', 'warn');
    case 'safety_config_updated': return say(`Safety limits changed${by}.`, 'info');
    case 'pump_forced_off': return say('The pump was switched off by a safety lockout.', 'warn');
    case 'pump_stop_failed': return say('The pump did not switch off when told. Check it now.', 'bad');
    case 'relay_controller_unreachable':
    case 'relay_controller_offline': return say('Lost touch with the relay controller. Relays held their last state.', 'bad');
    case 'relay_controller_recovered': return say('Back in touch with the relay controller.', 'ok');
    case 'relay_command_failed': return say('A relay did not answer a command. Worth a look.', 'bad');
    case 'relays_all_off': return say(`Every relay switched off${by}.`, 'warn');
    case 'probe_out_of_media': return say('A soil probe looks like it is out of the soil.', 'warn');
    case 'probe_reseated': return say('A soil probe is back in the soil.', 'ok');
    case 'device_status_change': return say(d.status === 'offline' ? `A sensor stopped reporting${d.device_key ? ' (' + d.device_key.replace(/_/g, ' ') + ')' : ''}.` : `A sensor is reporting again${d.device_key ? ' (' + d.device_key.replace(/_/g, ' ') + ')' : ''}.`, d.status === 'offline' ? 'warn' : 'ok');
    case 'zone_config_updated': return say(`${shelf || 'A shelf'}'s settings changed${by}.`, 'info');
    case 'moisture_control_updated': return say(`${shelf || 'A shelf'}'s watering rule changed${by}.`, 'info');
    case 'species_profile_saved': return say(`A plant profile was saved${by}.`, 'info');
    case 'species_profile_updated': return say(`A plant profile was updated${by}.`, 'info');
    case 'settings_updated': return say(`Rack settings changed${by}.`, 'info');
    case 'schedule_run': return say('A watering schedule ran.', 'ok');
    case 'schedule_run_blocked': return say('A watering schedule could not run.', 'warn');
    case 'batch_created': return say(tidy(e.message).replace(/^Batch/, 'Batch'), 'info');
    case 'batch_deleted': return say(tidy(e.message), 'warn');
    case 'user_signed_in': return say(`${e.actor && e.actor !== 'operator' ? e.actor : 'Someone'} signed in.`, 'info');
    case 'user_created': return say('A person was added.', 'info');
    case 'user_updated': return say('A person\'s account was changed.', 'info');
    case 'user_deleted': return say('A person was removed.', 'warn');
    case 'push_subscribed': return say('A phone signed up for notifications.', 'info');
    case 'vision_alert': return say(tidy(e.message), 'warn');
    case 'vision_alert_cleared': return say(tidy(e.message), 'ok');
    case 'vision_corrected': return say('Someone corrected the plants the camera found.', 'info');
    case 'vision_camera_added': return say('A camera was set up.', 'info');
    case 'vision_camera_removed': return say('A camera was removed.', 'warn');
    case 'vision_device_added': return say('A camera box was added.', 'info');
    case 'vision_device_removed': return say('A camera box was removed.', 'warn');
    case 'startup_complete': return say('The controller started up.', 'ok');
    case 'startup_safe_state': return say('Everything was switched to a safe state at start-up.', 'info');
    case 'shutdown_complete': return say('The controller shut down cleanly.', 'info');
    case 'system_shutdown_requested': return say(`The control box was told to power down${by}.`, 'warn');
    case 'retention_run': return say('Old readings were tidied up.', 'info');
    default: return say(tidy(e.message || type));
  }
}

// When, for a feed row: "Today 9:38 AM", "Yesterday 3:27 PM", "Nov 28 3:27 PM".
export function whenLabel(iso, now = new Date()) {
  const d = new Date(iso);
  if (isNaN(d)) return '';
  const t = d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
  const day = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const diff = Math.round((day(now) - day(d)) / 86400e3);
  if (diff === 0) return 'Today ' + t;
  if (diff === 1) return 'Yesterday ' + t;
  return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' }) + ' ' + t;
}
