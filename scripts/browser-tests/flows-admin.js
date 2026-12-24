// Staff flows: users and roles forms, orders and review moderation.
'use strict';
const assert = require('node:assert/strict');
const { confirmItIsYou } = require('./confirm');

async function chooseRole(page, selectSelector, roleName) {
	const ok = await page.evaluate(`(() => {
		const sel = document.querySelector(${JSON.stringify(selectSelector)});
		if (!sel) return false;
		const opt = [...sel.options].find(o => o.textContent.trim() === ${JSON.stringify(roleName)});
		if (!opt) return false;
		sel.value = opt.value;
		sel.dispatchEvent(new Event('change', { bubbles: true }));
		return true;
	})()`);
	assert.ok(ok, `role option ${roleName} exists`);
}

async function staffUsersForm(page) {
	await page.navigate('/admin/users');
	await page.waitFor('!!document.querySelector(".users-create-form")', 4000, 'staff create form');
	await page.fill('.users-create-form input[name="username"]', 'cashier1');
	await page.fill('.users-create-form input[name="name"]', 'Cashier One');
	await page.fill('.users-create-form input[name="email"]', 'cashier@example.com');
	await page.fill('.users-create-form input[name="password"]', 'cashierpass1');
	await chooseRole(page, '#role_id', 'Cashier');
	await page.waitForNavigation(() => page.click('.users-create-form button[type="submit"]'));
	await page.waitForText('Staff account created.');
	await page.waitForText('Cashier One');

	// A duplicate username is refused with a message on the page.
	await page.fill('.users-create-form input[name="username"]', 'cashier1');
	await page.fill('.users-create-form input[name="name"]', 'Cashier Two');
	await page.fill('.users-create-form input[name="email"]', 'cashier2@example.org');
	await page.fill('.users-create-form input[name="password"]', 'cashierpass2');
	await chooseRole(page, '#role_id', 'Cashier');
	await page.waitForNavigation(() => page.click('.users-create-form button[type="submit"]'));
	await page.waitForText('That username or email is already in use.');
}

async function submitNewRole(page) {
	await page.waitForNavigation(() => page.evaluate(`(() => {
		const form = document.querySelector('#new-role-name').closest('form');
		form.querySelector('button[type="submit"]').click();
		return true;
	})()`));
}

async function staffRolesForm(page) {
	await page.navigate('/admin/roles');
	await page.waitFor('!!document.querySelector("#new-role-name")', 4000, 'add role form');

	// Empty name after skipping browser validation shows the server message
	// after the shared confirmation step (the owner has no code linked yet).
	await page.evaluate(`document.querySelector('#new-role-name').closest('form').noValidate = true`);
	await submitNewRole(page);
	await confirmItIsYou(page, 'ownerpass123');
	await page.waitForText('Enter a role name.');

	await page.fill('#new-role-name', 'Stocker');
	const ticked = await page.evaluate(`(() => {
		const form = document.querySelector('#new-role-name').closest('form');
		const box = [...form.querySelectorAll('input[name="permissions"]')].find(i => i.value === 'items');
		if (!box) return false;
		box.click();
		return box.checked;
	})()`);
	assert.ok(ticked, 'items permission checkbox exists');
	await submitNewRole(page);
	await confirmItIsYou(page, 'ownerpass123');
	await page.waitFor(
		`[...document.querySelectorAll('.role-card input[name="name"]')].some(i => i.value === 'Stocker')`,
		4000, 'new role card'
	);
}

async function staffOrdersAndReviews(page, state) {
	await page.navigate('/admin/orders');
	await page.waitForText('Orders');
	assert.equal(await page.evaluate(`document.querySelectorAll('tbody tr').length`), 1, 'exactly one order was stored');
	await page.waitForText('#');

	await page.navigate(`/admin/orders/${state.orderId}`);
	await page.waitForText('Green Apples');
	await page.waitForNavigation(() => page.click('form[action$="/done"] button[type="submit"]'));
	await page.waitForText('DONE');

	await page.navigate('/admin/reviews');
	await page.waitForText('Camera apples are great');
	await page.waitForNavigation(() => page.evaluate(`(() => {
		const row = [...document.querySelectorAll('tbody tr')].find(tr => tr.innerText.includes('Camera apples are great'));
		if (!row) return false;
		const btn = row.querySelector('form[action$="/approve"] button[type="submit"]');
		if (!btn) return false;
		btn.click();
		return true;
	})()`));
	await page.waitForText('Review approved.');
	await page.waitForText('APPROVED');
}

module.exports = { staffUsersForm, staffRolesForm, staffOrdersAndReviews };
