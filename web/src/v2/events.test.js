import { describe, it, expect } from 'vitest';
import { describeEvent, actorPhrase, lockoutWords, whenLabel } from './events.js';

const ev = (event_type, extra = {}) => ({ level: 'info', event_type, message: '', occurred_at: '2026-12-04T14:00:00Z', ...extra });

describe('describeEvent', () => {
  it('names the shelf from the details and words a finished soak', () => {
    const r = describeEvent(ev('irrigation_cycle_complete', { message: 'zone zone_2 irrigation complete', details_json: '{"zone":"zone_2","result":"complete"}' }));
    expect(r).toEqual({ text: 'Shelf 02 finished its soak and drained back.', tone: 'ok', shelf: 'Shelf 02' });
  });

  it('falls back to the zone in the message when details are missing', () => {
    expect(describeEvent(ev('irrigation_cycle_failed', { level: 'error', message: 'zone zone_3 irrigation failed' })).text)
      .toBe("Shelf 03's soak failed. Worth a look.");
  });

  it('words a lockout result as a warning', () => {
    const r = describeEvent(ev('irrigation_cycle_locked_out', { level: 'warning', details_json: { zone: 'zone_1' } }));
    expect(r.tone).toBe('warn');
    expect(r.text).toBe('Shelf 01 could not water: a safety lockout is on.');
  });

  it('says who changed things, by surface or by name', () => {
    expect(describeEvent(ev('automation_disabled', { actor: 'manual_web' })).text)
      .toBe('Automatic watering turned off from the website. Shelves only water when someone presses Water now.');
    expect(describeEvent(ev('emergency_stop', { actor: 'maria' })).text)
      .toBe('Emergency stop by maria. Pump, valves and lights are held off.');
    expect(describeEvent(ev('maintenance_entered', { actor: 'api' })).text).toBe('Maintenance mode on. Automatic watering is paused.');
  });

  it('names the person who asked (details.user), with the screen they used', () => {
    expect(describeEvent(ev('automation_disabled', { actor: 'manual_web', details_json: '{"user":"maria"}' })).text)
      .toBe('Automatic watering turned off by maria from the website. Shelves only water when someone presses Water now.');
    expect(describeEvent(ev('irrigation_cycle_started', { actor: 'manual_touch', details: { zone: 'zone_2', user: 'Rack Console' } })).text)
      .toBe('Shelf 02 started a soak by Rack Console from the rack screen.');
  });

  it('words lights and fans overrides, including which way they were forced', () => {
    expect(describeEvent(ev('lighting_override', { message: 'lighting manually forced on', actor: 'manual_touch' })).text)
      .toBe('Lights switched on from the rack screen. They go back to the schedule on their own.');
    expect(describeEvent(ev('fans_override_expired')).text).toBe('Fans went back to their schedule after a hold by hand.');
    expect(describeEvent(ev('lighting_command_failed', { level: 'error' })).tone).toBe('bad');
  });

  it('names lockouts in plain words, and tells a self-clearing one apart', () => {
    expect(describeEvent(ev('safety_lockout', { level: 'warning', details_json: '{"lockout":"pump_no_flow"}' })).text)
      .toBe('Watering locked out: the pump ran and the reservoir did not go down.');
    expect(describeEvent(ev('safety_lockout_cleared', { message: 'lockout reservoir_low cleared (condition resolved)', details_json: '{"lockout":"reservoir_low"}' })).text)
      .toBe('Lockout cleared by itself: the reservoir is low is no longer true.');
    expect(describeEvent(ev('safety_lockout_cleared', { message: 'lockout pump_max_runtime cleared', actor: 'manual_web' })).text)
      .toBe('Lockout cleared from the website (the pump ran past its time limit).');
  });

  it('words relay controller trouble and recovery', () => {
    expect(describeEvent(ev('relay_controller_unreachable', { level: 'error' }))).toMatchObject({ tone: 'bad', text: 'Lost touch with the relay controller. Relays held their last state.' });
    expect(describeEvent(ev('relay_controller_recovered')).text).toBe('Back in touch with the relay controller.');
  });

  it('falls back to a tidied daemon message for a type it does not know', () => {
    expect(describeEvent(ev('something_new', { level: 'warning', message: 'zone_2 did a thing — check it' })))
      .toEqual({ text: 'Shelf 02 did a thing: check it.', tone: 'warn', shelf: 'Shelf 02' });
    expect(describeEvent(ev('only_a_type')).text).toBe('Only a type.');
  });

  it('survives broken details and an empty row', () => {
    expect(describeEvent(ev('irrigation_cycle_started', { details_json: '{not json', message: 'zone_4 start' })).text).toBe('Shelf 04 started a soak.');
    expect(describeEvent(null).text).toBe('');
  });

  it('never claims a user name for a redacted public row', () => {
    expect(describeEvent(ev('user_signed_in', { actor: 'operator' })).text).toBe('Someone signed in.');
    expect(actorPhrase('operator')).toBe('by an operator');
  });
});

describe('helpers', () => {
  it('lockoutWords tidies unknown keys', () => {
    expect(lockoutWords('pump_max_runtime')).toBe('the pump ran past its time limit');
    expect(lockoutWords('new_thing')).toBe('new thing');
  });
  it('whenLabel says today and yesterday', () => {
    const now = new Date(2026, 11, 4, 15, 0);
    expect(whenLabel(new Date(2026, 11, 4, 9, 38).toISOString(), now)).toMatch(/^Today /);
    expect(whenLabel(new Date(2026, 11, 3, 19, 47).toISOString(), now)).toMatch(/^Yesterday /);
    expect(whenLabel(new Date(2026, 10, 28, 9, 0).toISOString(), now)).not.toMatch(/^(Today|Yesterday)/);
    expect(whenLabel('nope', now)).toBe('');
  });
});
