// Reads `go test -json` output, prints it in short form, and fails any test
// that takes longer than its time limit.
//
//   node scripts/test-budget.js <go-test-json-file> [multiplier]
//
// Every top-level test gets 2 seconds. scripts/test-budgets.txt lists the
// few tests allowed more. The multiplier stretches every limit (the race
// detector makes code about five times slower).
'use strict';
const fs = require('fs');
const path = require('path');

const DEFAULT_LIMIT = 2;
const [file, mult = '1'] = process.argv.slice(2);
const factor = Number(mult);

const limits = new Map();
for (const line of fs.readFileSync(path.join(__dirname, 'test-budgets.txt'), 'utf8').split(/\r?\n/)) {
	const m = line.match(/^(Test\w+)\s+(\d+(?:\.\d+)?)\s/);
	if (m) limits.set(m[1], Number(m[2]));
}

const output = new Map(); // "pkg Test" -> output lines
const results = [];
let failed = false;
const short = (p) => (p || '').replace(/^github\.com\/rafa\/go-shop\//, '');

for (const line of fs.readFileSync(file, 'utf8').split(/\r?\n/)) {
	if (!line.startsWith('{')) {
		if (line.trim()) console.log(line); // build errors and other plain text
		continue;
	}
	let e;
	try {
		e = JSON.parse(line);
	} catch {
		console.log(line);
		continue;
	}
	if (e.Action === 'build-output') process.stdout.write(e.Output);
	if (e.Action === 'build-fail' || (e.Action === 'fail' && !e.Test)) failed = true;
	if (e.Action === 'output') {
		if (e.Test) {
			const key = `${e.Package} ${e.Test.split('/')[0]}`;
			if (!output.has(key)) output.set(key, []);
			output.get(key).push(e.Output);
		} else if (e.Output !== 'PASS\n' && !e.Output.startsWith('=== ') && !e.Output.includes('[no test files]')) {
			process.stdout.write(e.Output); // "ok  pkg 1.2s", "FAIL pkg", panics
		}
	}
	if (e.Test && !e.Test.includes('/') && (e.Action === 'pass' || e.Action === 'fail')) {
		results.push({ pkg: e.Package, test: e.Test, secs: e.Elapsed, ok: e.Action === 'pass' });
	}
}

for (const r of results.filter((r) => !r.ok)) {
	failed = true;
	const lines = output.get(`${r.pkg} ${r.test}`) || [];
	console.log(`\n--- ${short(r.pkg)} ${r.test} failed. Last lines of its output:`);
	process.stdout.write(lines.slice(-60).join(''));
}

const slow = [];
for (const r of results) {
	const limit = (limits.get(r.test) ?? DEFAULT_LIMIT) * factor;
	if (r.secs > limit) slow.push(`${short(r.pkg)} ${r.test} took ${r.secs}s; its limit is ${limit}s`);
}
if (slow.length) {
	failed = true;
	console.log('\nToo slow (see scripts/test-budgets.txt and docs/plans/11-tests.md):');
	for (const s of slow) console.log(`  ${s}`);
}

const top = [...results].sort((a, b) => b.secs - a.secs).slice(0, 3);
if (top.length) console.log(`\nSlowest: ${top.map((r) => `${r.test} ${r.secs}s`).join(', ')}`);
process.exit(failed ? 1 : 0);
