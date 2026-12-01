// node --test tools/species-sync
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { herbRow, makeIdFor, propagationMethod, readKnownIds, renderGo, woodyRow } from './catalog.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const catalog = path.join(here, '..', '..', 'internal', 'species', 'catalog_website.go');

test('reads every ID in the checked-in catalog', () => {
  const known = readKnownIds(fs.readFileSync(catalog, 'utf8'));
  const count = (fs.readFileSync(catalog, 'utf8').match(/^\t\{/gm) || []).length;
  assert.equal(Object.keys(known).length, count);
  assert.equal(known['mahonia trifoliolata'], 'MATR');
});

test('same Latin name, same ID, even from the numeric fallback', () => {
  // Fill every letter mix for "Aa bbbb" so the numeric branch is used.
  const known = { x1: 'AABB', x2: 'ABBB', x3: 'AAAB' };
  const idFor = makeIdFor(known);
  const first = idFor('Aa bbbb');
  assert.equal(first, 'AA00');
  assert.equal(idFor('Aa bbbb'), first);
  assert.equal(idFor('AA BBBB'), first);
  assert.equal(idFor('Aa cccc'), 'AACC');
});

test('new IDs never collide', () => {
  const idFor = makeIdFor({});
  const ids = ['Quercus macrocarpa', 'Quercus marilandica', 'Quercus muehlenbergii', 'Quercus mohriana']
    .map((latin) => idFor(latin));
  assert.equal(new Set(ids).size, ids.length);
  for (const id of ids) assert.match(id, /^[A-Z0-9]{4}$/);
});

test('rendering and reading back keeps every ID', () => {
  const rows = [
    { id: 'MATR', common: 'Agarita', latin: 'Mahonia trifoliolata', category: 'shrub', method: 'hybrid', difficulty: 4, note: 'website plate N' },
    { id: 'QU07', common: 'Odd "quoted" oak', latin: 'Quercus x "hybrid"', category: 'canopy', method: 'seed', difficulty: 0, note: 'test' },
  ];
  const known = readKnownIds(renderGo(rows, 1, 1));
  assert.deepEqual(known, { 'mahonia trifoliolata': 'MATR', 'quercus x "hybrid"': 'QU07' });
});

test('a second run on unchanged input gives the same IDs', () => {
  const latins = ['Mahonia trifoliolata', 'Aa bbbb', 'Aa bbbc', 'Taxodium distichum'];
  const once = makeIdFor({});
  const rows = latins.map((latin) => ({ id: once(latin), common: latin, latin, category: 'shrub', method: 'seed', difficulty: 0, note: '' }));
  const twice = makeIdFor(readKnownIds(renderGo(rows, 4, 0)));
  assert.deepEqual(latins.map((l) => twice(l)), rows.map((r) => r.id));
});

test('propagation method from the website text', () => {
  assert.equal(propagationMethod('Seed, cold-moist stratified 60 days'), 'seed');
  assert.equal(propagationMethod('Softwood cuttings in June'), 'cuttings');
  assert.equal(propagationMethod('Root suckers or division'), 'cuttings');
  assert.equal(propagationMethod('Seed; also hardwood cuttings'), 'hybrid');
  assert.equal(propagationMethod('Plugs or seed'), 'hybrid');
});

test('website records become catalog rows', () => {
  const idFor = makeIdFor({});
  assert.deepEqual(
    woodyRow({ latin: 'Mahonia trifoliolata', common: 'Agarita', group: 'shrub', method: 'Seed or cuttings', diff: '4', code: 'N' }, idFor),
    { id: 'MATR', common: 'Agarita', latin: 'Mahonia trifoliolata', category: 'shrub', method: 'hybrid', difficulty: 4, note: 'website plate N' },
  );
  assert.deepEqual(
    herbRow({ tag: 'Bouteloua curtipendula', sp: 'Sideoats Grama', type: 'Grass', method: 'Seed' }, idFor),
    { id: 'BOCU', common: 'Sideoats Grama', latin: 'Bouteloua curtipendula', category: 'grass', method: 'seed', difficulty: 0, note: 'website library (grass)' },
  );
  assert.equal(herbRow({ tag: 'Typha x', sp: 'Odd', type: 'Sedge', method: 'Division' }, idFor).category, 'sedge');
  assert.equal(woodyRow({ latin: 'A b', common: 'X', group: 'vine', method: 'Seed', diff: '', code: 'Z' }, idFor).difficulty, 0);
});
