// Prints the covered statement share for each package from a Go coverage
// profile (scripts/test.sh writes one with go test -coverprofile).
//
//   node scripts/coverage.js <coverprofile>
'use strict';
const fs = require('fs');
const path = require('path');

const file = process.argv[2];
if (!file) {
	console.error('usage: node scripts/coverage.js <coverprofile>');
	process.exit(2);
}

const modulePrefix = 'github.com/rafa/go-shop/';
const packages = new Map(); // package -> {covered, total}

for (const line of fs.readFileSync(file, 'utf8').split(/\r?\n/)) {
	if (!line || line.startsWith('mode:')) continue;
	const parts = line.split(' ');
	if (parts.length < 3) continue;
	const filePart = parts[0].slice(0, parts[0].lastIndexOf(':'));
	const rel = filePart.startsWith(modulePrefix) ? filePart.slice(modulePrefix.length) : filePart;
	const pkg = path.posix.dirname(rel);
	const stmts = Number(parts[1]);
	const count = Number(parts[2]);
	const entry = packages.get(pkg) || { covered: 0, total: 0 };
	entry.total += stmts;
	if (count > 0) entry.covered += stmts;
	packages.set(pkg, entry);
}

let totalCovered = 0;
let totalStmts = 0;
for (const [pkg, entry] of [...packages.entries()].sort((a, b) => a[0].localeCompare(b[0]))) {
	const pct = entry.total ? (100 * entry.covered / entry.total) : 0;
	console.log(`${pct.toFixed(1).padStart(5)}%  ${pkg}  (${entry.covered}/${entry.total} statements)`);
	totalCovered += entry.covered;
	totalStmts += entry.total;
}
if (totalStmts) {
	console.log(`${(100 * totalCovered / totalStmts).toFixed(1).padStart(5)}%  all packages  (${totalCovered}/${totalStmts} statements)`);
}

// Optional minimums: lines "package percent" in scripts/coverage-min.txt.
let below = false;
const minFile = path.join(__dirname, 'coverage-min.txt');
if (fs.existsSync(minFile)) {
	for (const line of fs.readFileSync(minFile, 'utf8').split(/\r?\n/)) {
		const trimmed = line.trim();
		if (!trimmed || trimmed.startsWith('#')) continue;
		const [pkg, minText] = trimmed.split(/\s+/);
		const min = Number(minText);
		const entry = packages.get(pkg);
		const pct = entry && entry.total ? (100 * entry.covered / entry.total) : 0;
		if (!(pct >= min)) {
			console.error(`Coverage below the minimum: ${pkg} ${pct.toFixed(1)}% < ${min}%`);
			below = true;
		}
	}
}
if (below) process.exit(1);