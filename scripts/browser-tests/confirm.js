// Handles the shared "confirm it's you" page after a sensitive form submit.
'use strict';

async function confirmItIsYou(page, password, code = '') {
	await page.waitFor('!!document.querySelector("[data-confirm-form]")', 4000, 'confirm page');
	await page.fill('form[data-confirm-form] input[name="confirm_password"]', password);
	if (code) {
		await page.fill('form[data-confirm-form] input[name="confirm_code"]', code);
	}
	await page.waitForNavigation(() => page.click('form[data-confirm-form] button[type="submit"]'));
}

module.exports = { confirmItIsYou };
