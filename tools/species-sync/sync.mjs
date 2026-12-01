// species-sync: build the controller's species catalog from the website, so
// the species picker offers everything the website lists.
//
//   node tools/species-sync/sync.mjs [path/to/website]
//
// Reads the website's two species lists (fs-species.jsx: woody plates;
// fs-data.jsx: grasses, wildflowers and wetland plants of the library) and
// writes internal/species/catalog_website.go. IDs already in use are kept,
// keyed by Latin name, so saved species profiles still match. Run it after
// species are added on the website, then build and push as usual. The
// catalog rules live in catalog.mjs; test them with `node --test tools/species-sync`.
import fs from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { herbRow, makeIdFor, readKnownIds, renderGo, woodyRow } from './catalog.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '..', '..');
// Without an argument, the website checkout is looked for where it sits on
// the development machine, beside this repo's parent folder.
const defaultSite = path.join(repo, '..', '..', 'Shorts Resort Field Station', 'website');
const site = path.resolve(process.argv[2] || defaultSite);
if (!fs.existsSync(path.join(site, 'fs-species.jsx'))) {
  console.error('usage: node tools/species-sync/sync.mjs path/to/website');
  console.error('no website species list (fs-species.jsx) at ' + site);
  process.exit(2);
}
const out = path.join(repo, 'internal', 'species', 'catalog_website.go');

function load(file) {
  const ctx = { window: {}, React: { createElement: () => null } };
  vm.createContext(ctx);
  vm.runInContext(fs.readFileSync(path.join(site, file), 'utf8'), ctx, { filename: file });
  return ctx.window;
}
const woody = load('fs-species.jsx').FS_SPECIES;
const herb = load('fs-data.jsx').FS_LIB_SPECIES;
if (!woody?.length || !herb?.length) throw new Error('could not read the website species lists from ' + site);

// IDs in use now, by Latin name (lower case), from the current generated file.
const idFor = makeIdFor(fs.existsSync(out) ? readKnownIds(fs.readFileSync(out, 'utf8')) : {});
const rows = [...woody.map((s) => woodyRow(s, idFor)), ...herb.map((s) => herbRow(s, idFor))];
rows.sort((a, b) => a.common.localeCompare(b.common));
const go = renderGo(rows, woody.length, herb.length);
fs.writeFileSync(out, go);
try {
  execFileSync('gofmt', ['-w', out], { stdio: ['ignore', 'inherit', 'inherit'] });
} catch (e) {
  // Only a missing gofmt is passed over; a file gofmt rejects stops the run.
  if (e.code !== 'ENOENT') throw new Error('gofmt rejected ' + out + ' (its message is above)');
  console.warn('gofmt not found; run it on ' + out);
}
console.log(`wrote ${path.relative(repo, out)}: ${rows.length} species (${woody.length} woody, ${herb.length} herbaceous)`);
