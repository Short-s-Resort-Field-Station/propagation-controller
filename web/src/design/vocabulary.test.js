// Every status name the adapter can assign has colours on every surface.
import { describe, it, expect } from 'vitest';
import { SHELF, RACK } from '../common/status.js';
import { STATUS, RACK_STATUS } from './vocabulary.js';

describe('status vocabulary', () => {
  it('has colours for every status name', () => {
    for (const name of Object.values(SHELF)) expect(STATUS[name], name).toBeTruthy();
    for (const name of Object.values(RACK)) expect(RACK_STATUS[name], name).toBeTruthy();
  });
});
