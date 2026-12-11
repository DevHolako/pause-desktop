// Usage : node tools/golden/regen.js <pause-desktop>/src/shared internal/core/testdata/golden.json internal/core/testdata/golden.json
// (relit les entrées du fichier et recalcule les sorties avec les fichiers JavaScript actuels).
// Recompute golden outputs from the CURRENT shared/*.js for the inputs in an existing golden file.
const fs = require('fs'), vm = require('vm');
const [,, sharedDir, inFile, outFile] = process.argv;
const ctx = { console, Date, Math, Number, String, Object, Array, JSON };
vm.createContext(ctx);
for (const f of ['salat-core.js', 'day-core.js', 'salat-card.js']) vm.runInContext(fs.readFileSync(`${sharedDir}/${f}`, 'utf8'), ctx);
const g = JSON.parse(fs.readFileSync(inFile, 'utf8'));
const enc = (v) => JSON.parse(JSON.stringify(v, (k, x) => (typeof x === 'number' && Number.isNaN(x) ? 'NaN' : x)));
const run = (src) => vm.runInContext(src, ctx);
let diffs = 0;
const cmp = (sec, i, old, now) => { if (JSON.stringify(enc(old)) !== JSON.stringify(enc(now))) { if (diffs++ < 5) console.log('DIFF', sec, i, JSON.stringify(old), JSON.stringify(enc(now))); } };
g.compute.forEach((c, i) => { ctx.__c = c; run('applyDayRulesConfig(__c.config); __o = computeDay(__c.input)'); cmp('compute', i, c.output, ctx.__o); c.output = enc(ctx.__o); });
g.alerts.forEach((c, i) => { ctx.__c = c; run('__o = activeSalatAlert(__c.day, __c.lead, __c.nowSecs, __c.today || "2026-12-10")'); cmp('alerts', i, c.output, ctx.__o); c.output = enc(ctx.__o); });
g.nexts.forEach((c, i) => { ctx.__c = c; run('__o = nextPrayer(__c.times, __c.nowSecs)'); cmp('nexts', i, c.output, ctx.__o); c.output = enc(ctx.__o); });
g.fmt.forEach((c, i) => { ctx.__c = c; run('__o = { hm: minsToHM(__c.mins === "NaN" ? NaN : __c.mins), dur: formatDuration(__c.mins === "NaN" ? NaN : __c.mins) }'); cmp('fmt', i, { hm: c.hm, dur: c.dur }, ctx.__o); c.hm = ctx.__o.hm; c.dur = ctx.__o.dur; });
g.keys.forEach((c, i) => { ctx.__c = c; run('__o = { key: moroccoDateKey(__c.ts), hm: formatMoroccoHM(__c.ts) }'); cmp('keys', i, { key: c.key, hm: c.hm }, ctx.__o); c.key = ctx.__o.key; c.hm = ctx.__o.hm; });
delete g.target; delete g.duration; // simulate* stay in renderer JS
fs.writeFileSync(outFile, JSON.stringify(g));
console.log('diffs vs old golden:', diffs, 'sections:', Object.fromEntries(Object.entries(g).map(([k, v]) => [k, v.length])));
