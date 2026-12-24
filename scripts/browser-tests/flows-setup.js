// Staff flows: first setup, login, item form and recipe form.
'use strict';
const assert = require('node:assert/strict');

async function firstSetup(page, state, setupCode) {
	await page.navigate('/');
	await page.waitForText('Welcome to Shop');
	await page.waitForNavigation(() => page.click('a[href="/setup?step=2"]'));
	await page.waitForText('Create Owner Account');

	// A wrong code must show the server's message.
	await page.fill('input[name="setup_code"]', '0000000000000000');
	await page.fill('input[name="username"]', 'owner');
	await page.fill('input[name="name"]', 'Owner');
	await page.fill('input[name="email"]', 'owner@example.com');
	await page.fill('input[name="password"]', 'ownerpass123');
	await page.fill('input[name="confirm_password"]', 'ownerpass123');
	await page.waitForNavigation(() => page.click('.setup-form button[type="submit"]'));
	await page.waitForText('Invalid setup code');

	await page.fill('input[name="setup_code"]', setupCode);
	await page.fill('input[name="username"]', 'owner');
	await page.fill('input[name="name"]', 'Owner');
	await page.fill('input[name="email"]', 'owner@example.com');
	await page.fill('input[name="password"]', 'ownerpass123');
	await page.fill('input[name="confirm_password"]', 'ownerpass123');
	await page.waitForNavigation(() => page.click('.setup-form button[type="submit"]'));
	await page.waitForLocation('/admin/login');
	await page.waitForText('Admin Login');
}

async function staffLogin(page) {
	await page.fill('form.admin-login-form input[name="username"]', 'owner');
	await page.fill('form.admin-login-form input[name="password"]', 'wrong-password');
	await page.waitForNavigation(() => page.click('form.admin-login-form button[type="submit"]'));
	await page.waitForText('Invalid username or password');

	await page.fill('form.admin-login-form input[name="username"]', 'owner');
	await page.fill('form.admin-login-form input[name="password"]', 'ownerpass123');
	await page.waitForNavigation(() => page.click('form.admin-login-form button[type="submit"]'));
	await page.waitForLocation('/admin');
	await page.waitForText('Quick Actions');
}

async function staffItemForm(page, state) {
	await page.navigate('/admin/inventory');
	await page.click('button[hx-get="/admin/inventory/new"]');
	await page.waitFor('!!document.querySelector(\'#edit-panel input[name="name"]\')', 4000, 'item form');
	await page.fill('#edit-panel input[name="name"]', 'Green Apples');
	await page.fill('#edit-panel input[name="barcode"]', '4006381333931');
	await page.fill('#edit-panel input[name="category"]', 'Fruit');
	await page.fill('#edit-panel input[name="price"]', '2.50');
	await page.fill('#edit-panel input[name="stock"]', '12');
	await page.check('#edit-panel input[name="promo"]');
	await page.click('#edit-panel form button[type="submit"]');
	await page.waitFor(
		`[...document.querySelectorAll('#inventory-tbody tr')].some(tr => tr.innerText.includes('Green Apples'))`,
		4000, 'new item row'
	);
	state.itemId = await page.evaluate(`(() => {
		const tr = [...document.querySelectorAll('#inventory-tbody tr')].find(tr => tr.innerText.includes('Green Apples'));
		return tr ? tr.id.replace('row-', '') : '';
	})()`);
	assert.ok(state.itemId, 'new item row has an id');

	// A duplicate barcode comes back as a toast, and the form stays.
	await page.click('button[hx-get="/admin/inventory/new"]');
	await page.waitFor('!!document.querySelector(\'#edit-panel input[name="name"]\')', 4000, 'item form again');
	await page.fill('#edit-panel input[name="name"]', 'Second Apples');
	await page.fill('#edit-panel input[name="barcode"]', '4006381333931');
	await page.fill('#edit-panel input[name="price"]', '1.00');
	await page.fill('#edit-panel input[name="stock"]', '1');
	await page.click('#edit-panel form button[type="submit"]');
	await page.waitFor(
		`[...document.querySelectorAll('.toast-error .toast-message')].some(el => el.innerText.includes('Another item already uses this barcode.'))`,
		4000, 'duplicate barcode toast'
	);
}

async function staffRecipeForm(page, state) {
	await page.navigate('/admin/recipes');
	await page.click('button[hx-get="/admin/recipes/new"]');
	await page.waitFor('!!document.querySelector(\'#recipe-panel input[name="name"]\')', 4000, 'recipe form');

	// Skip the browser's own validation to see the server's message.
	await page.evaluate(`document.querySelector('#recipe-panel form').noValidate = true`);
	await page.fill('#recipe-panel input[name="name"]', 'Apple Pie');
	await page.fill('#recipe-panel input[name="feeds"]', '0');
	await page.click('#recipe-panel form button[type="submit"]');
	await page.waitFor(
		`[...document.querySelectorAll('.toast-error .toast-message')].some(el => el.innerText.includes('Serves must be a number from 1 to 100.'))`,
		4000, 'recipe error toast'
	);

	await page.fill('#recipe-panel input[name="feeds"]', '4');
	await page.fill('input[data-recipe-search]', 'Green');
	await page.waitFor('!!document.querySelector(\'.item-result [data-add-ingredient-id]\')', 4000, 'recipe search result');
	await page.click('.item-result [data-add-ingredient-id]');
	await page.waitFor('!!document.querySelector(\'#recipe-panel .ingredient-chip\')', 4000, 'ingredient chip');
	await page.click('#recipe-panel form button[type="submit"]');
	await page.waitFor(
		`document.querySelector('#recipes-grid') && document.querySelector('#recipes-grid').innerText.includes('Apple Pie')`,
		4000, 'recipe in grid'
	);
}

module.exports = { firstSetup, staffLogin, staffItemForm, staffRecipeForm };
