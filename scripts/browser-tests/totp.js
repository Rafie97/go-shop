// Small TOTP generator for the browser tests (RFC 6238, SHA-1, 6 digits).
'use strict';
const crypto = require('node:crypto');

function base32Decode(secret) {
	const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
	let bits = '';
	for (const ch of secret.toUpperCase().replace(/=+$/, '')) {
		const idx = alphabet.indexOf(ch);
		if (idx < 0) throw new Error(`bad base32 character ${ch}`);
		bits += idx.toString(2).padStart(5, '0');
	}
	const bytes = [];
	for (let i = 0; i + 8 <= bits.length; i += 8) {
		bytes.push(parseInt(bits.slice(i, i + 8), 2));
	}
	return Buffer.from(bytes);
}

function totp(secret, ms = Date.now()) {
	const step = Math.floor(ms / 30000);
	const counter = Buffer.alloc(8);
	counter.writeBigUInt64BE(BigInt(step));
	const digest = crypto.createHmac('sha1', base32Decode(secret)).update(counter).digest();
	const offset = digest[digest.length - 1] & 0x0f;
	const value = ((digest[offset] & 0x7f) << 24) | (digest[offset + 1] << 16) |
		(digest[offset + 2] << 8) | digest[offset + 3];
	return { code: String(value % 1000000).padStart(6, '0'), step };
}

// Read the wall clock again after sleeping: the host clock can move backward.
async function waitForFreshStep(state, {
	now = Date.now,
	sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
} = {}) {
	const target = (state.lastUsedTOTPStep + 1) * 30000 + 400;
	const deadline = performance.now() + 60_000;
	for (;;) {
		const current = now();
		if (current >= target) return current;
		const wait = target - current;
		if (!Number.isFinite(wait) || wait > deadline - performance.now()) {
			throw new Error('The wall clock did not reach a fresh authenticator code window');
		}
		await sleep(wait);
	}
}

module.exports = { base32Decode, totp, waitForFreshStep };
