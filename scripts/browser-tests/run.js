// Runs the real-browser tests against a Chrome container driven over CDP.
'use strict';
const { connectCDP, withTimeout } = require('./cdp');
const { BrowserPage } = require('./page');
const setupFlows = require('./flows-setup');
const adminFlows = require('./flows-admin');
const shopperFlows = require('./flows-shopper');
const authenticatorFlows = require('./flows-authenticator');
const paymentFlows = require('./flows-payment');
const { waitForFreshStep } = require('./totp');
const { runResponsive } = require('./responsive');

const CDP_PORT = process.env.CDP_PORT || '9222';
const APP_URL = process.env.APP_URL || 'http://localhost:8080';
const SETUP_CODE = process.env.SETUP_CODE || '';
const ARTIFACT_DIR = process.env.ARTIFACT_DIR || '';

let passed = 0;
let failed = 0;

async function main() {
	const cdp = await connectCDP('127.0.0.1', CDP_PORT);
	const page = new BrowserPage(cdp, APP_URL, ARTIFACT_DIR);
	await page.init();
	await page.setViewport(1280, 900);
	await page.clearCookies();

	async function runCheck(name, fn, screenshotName = name) {
		const started = performance.now();
		try {
			await withTimeout(fn(), 10000, name);
			page.assertNoErrors(name);
			passed++;
			console.log(`ok - ${name} (${Math.round(performance.now() - started)}ms)`);
			return true;
		} catch (err) {
			failed++;
			console.error(`FAIL - ${name}: ${err.message}`);
			await page.screenshot(screenshotName);
			return false;
		}
	}

	const state = {};
	const steps = [
		['staff: first setup creates the owner', () => setupFlows.firstSetup(page, state, SETUP_CODE)],
		['staff: login shows errors and signs in', () => setupFlows.staffLogin(page)],
		['staff: item form saves and shows the barcode error', () => setupFlows.staffItemForm(page, state)],
		['staff: recipe form shows the error and saves', () => setupFlows.staffRecipeForm(page, state)],
		['staff: users form creates staff and refuses a duplicate', () => adminFlows.staffUsersForm(page)],
		['staff: roles form creates a role and shows the name error', () => adminFlows.staffRolesForm(page)],
		['staff: links an authenticator app', () => authenticatorFlows.linkAuthenticator(page, state)],
		['shopper: scans a barcode with the fake camera', () => shopperFlows.shopperScan(page, state)],
		['shopper: map search, double-tap checkout and receipt', () => shopperFlows.shopperSearchCartReceipt(page, state)],
		['shopper: wishlists', () => shopperFlows.shopperWishlist(page, state)],
		['shopper: review', () => shopperFlows.shopperReview(page, state)],
		['staff: orders and review moderation', () => adminFlows.staffOrdersAndReviews(page, state)],
		['staff: signs in from a second device with a recovery code', () => authenticatorFlows.loginSecondDevice(page, state)],
		['staff: changes a role with an authenticator code', () => authenticatorFlows.changeRoleWithCode(page, state), async () => {
			state.freshCodeTime = await waitForFreshStep(state);
		}],
	];
	for (const [name, fn, before] of steps) {
		if (before) {
			await before();
		}
		const ok = await runCheck(name, async () => {
			page.resetErrors();
			await fn();
		});
		if (!ok) {
			console.error('Stopping flows: a required step failed.');
			break;
		}
	}

	if (state.itemId) {
		await runResponsive(page, state, runCheck);
	} else {
		console.error('Skipping responsive checks: no item was created.');
		failed++;
	}

	for (const [name, fn] of [
		['shopper: bitcoin payment shows paid', () => paymentFlows.paidTransition(page)],
		['shopper: expired bitcoin invoice still shows paid', () => paymentFlows.expiredThenPaid(page)],
		['shopper: unchecked earlier bitcoin payment keeps status and still shows paid', () => paymentFlows.uncheckedThenPaid(page)],
	]) {
		await runCheck(name, async () => {
			page.resetErrors();
			await fn();
		});
	}

	console.log(`\n${passed} passed, ${failed} failed`);
	cdp.close();
	process.exit(failed ? 1 : 0);
}

main().catch((err) => {
	console.error('browser tests failed to run:', err);
	process.exit(1);
});
