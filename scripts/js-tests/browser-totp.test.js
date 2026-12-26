'use strict';
const assert = require('node:assert/strict');
const { test } = require('node:test');
const { waitForFreshStep } = require('../browser-tests/totp');

test('browser authenticator waits again if the wall clock moves backward', async () => {
	const times = [29_900, 29_000, 30_400];
	const waits = [];
	const freshAt = await waitForFreshStep({ lastUsedTOTPStep: 0 }, {
		now: () => times.shift(),
		sleep: async (ms) => waits.push(ms),
	});
	assert.deepEqual(waits, [500, 1400]);
	assert.equal(freshAt, 30_400);
});
