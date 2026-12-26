// Authenticator flows: link the app, sign in from a second device and confirm
// a role change with a code.
'use strict';
const assert = require('node:assert/strict');
const { confirmItIsYou } = require('./confirm');
const { totp } = require('./totp');

async function linkAuthenticator(page, state) {
	await page.navigate('/admin/authenticator');
	await page.waitFor('!!document.querySelector(\'form[action="/admin/authenticator/start"]\')', 4000, 'link button');
	assert.equal(await page.exists('img.qr-code'), false, 'no QR before linking');

	await page.waitForNavigation(() => page.click('form[action="/admin/authenticator/start"] button[type="submit"]'));
	await confirmItIsYou(page, 'ownerpass123');
	await page.waitForText('Scan the QR code', 4000);
	assert.ok(await page.exists('img.qr-code'), 'pending page shows a QR code');
	const secret = await page.evaluate(`(() => {
		const el = document.querySelector('.authenticator-secret code');
		return el ? el.textContent.trim() : '';
	})()`);
	assert.ok(secret, 'setup key shown while linking');
	state.authSecret = secret;

	const { code, step } = totp(secret);
	await page.fill('input[name="code"]', code);
	await page.waitForNavigation(() => page.click('form[action="/admin/authenticator/confirm"] button[type="submit"]'));
	await page.waitForText('Save your recovery codes', 4000);
	const codes = await page.evaluate(`[...document.querySelectorAll('.recovery-codes code')].map(el => el.textContent.trim())`);
	assert.equal(codes.length, 8, 'eight recovery codes shown');
	state.recoveryCodes = codes;
	state.lastUsedTOTPStep = step;

	await page.navigate('/admin/authenticator');
	await page.waitForText('An authenticator app is linked', 4000);
	assert.equal(await page.exists('img.qr-code'), false, 'QR hidden after linking');
	const text = await page.evaluate(`document.body.innerText`);
	assert.ok(!text.includes(secret), 'secret not shown after linking');
}

async function loginSecondDevice(page, state) {
	await page.clearCookies();
	await page.navigate('/admin/login');
	await page.fill('form.admin-login-form input[name="username"]', 'owner');
	await page.fill('form.admin-login-form input[name="password"]', 'ownerpass123');
	await page.waitForNavigation(() => page.click('form.admin-login-form button[type="submit"]'));
	await page.waitFor('!!document.querySelector(\'input[name="code"]\')', 4000, 'login code form');
	assert.ok(state.recoveryCodes.length > 0, 'a recovery code is available');
	const recovery = state.recoveryCodes.shift();
	await page.fill('input[name="code"]', recovery);
	await page.waitForNavigation(() => page.click('form.admin-login-form button[type="submit"]'));
	await page.waitForText('Quick Actions', 4000);
}

async function changeRoleWithCode(page, state) {
	await page.navigate('/admin/roles');
	await page.waitFor('!!document.querySelector("#new-role-name")', 4000, 'roles page');
	const ticked = await page.evaluate(`(() => {
		const form = [...document.querySelectorAll('.role-card form.role-form')].find(f => {
			const input = f.querySelector('input[name="name"]');
			return input && input.value === 'Stocker';
		});
		if (!form) return false;
		const box = [...form.querySelectorAll('input[name="permissions"]')].find(i => i.value === 'orders');
		if (!box) return false;
		if (!box.checked) box.click();
		return box.checked;
	})()`);
	assert.ok(ticked, 'Stocker role has the orders checkbox');

	await page.waitForNavigation(() => page.evaluate(`(() => {
		const form = [...document.querySelectorAll('.role-card form.role-form')].find(f => {
			const input = f.querySelector('input[name="name"]');
			return input && input.value === 'Stocker';
		});
		form.querySelector('button[type="submit"]').click();
		return true;
	})()`));
	await page.waitFor('!!document.querySelector("[data-confirm-form]")', 4000, 'role confirm page');
	assert.ok(await page.exists('form[data-confirm-form] input[name="confirm_code"]'), 'role change asks for a code');

	const { code, step } = totp(state.authSecret, state.freshCodeTime);
	await confirmItIsYou(page, 'ownerpass123', code);
	state.lastUsedTOTPStep = Math.max(state.lastUsedTOTPStep, step);
	await page.waitForText('Role saved.', 4000);
	const saved = await page.evaluate(`(() => {
		const form = [...document.querySelectorAll('.role-card form.role-form')].find(f => {
			const input = f.querySelector('input[name="name"]');
			return input && input.value === 'Stocker';
		});
		const box = form && [...form.querySelectorAll('input[name="permissions"]')].find(i => i.value === 'orders');
		return !!(box && box.checked);
	})()`);
	assert.ok(saved, 'changed role permissions were saved');
}

module.exports = { linkAuthenticator, loginSecondDevice, changeRoleWithCode };
