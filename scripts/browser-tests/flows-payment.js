// Shopper payment flows: seeded pending invoices end in Paid and Expired,
// driven by the real status poller and the real database.
'use strict';
const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');

const ADDRESS = 'shop@example.com';

function sql(query) {
	const container = process.env.DB_CONTAINER;
	if (!container) throw new Error('DB_CONTAINER is required for the payment browser flows');
	return execFileSync('docker', [
		'exec', container, 'psql', '-U', 'goshop', '-d', 'goshop',
		'-v', 'ON_ERROR_STOP=1', '-At', '-q', '-c', query,
	], { encoding: 'utf8' }).trim();
}

function seedOrderPayment() {
	const order = sql(`INSERT INTO orders (id, checkout_key, status, subtotal, tax, total, item_count, created_at)
		VALUES (gen_random_uuid(), gen_random_uuid(), 'open', 10.00, 0, 10.00, 1, NOW())
		RETURNING id || ' ' || order_number`).split(' ');
	const orderID = order[0];
	const orderNumber = Number(order[1]);
	const paymentID = sql(`INSERT INTO payments (id, order_id, address, payment_hash, invoice, verify_url,
			amount_sat, usd_per_btc, status, expires_at, created_at)
		VALUES (gen_random_uuid(), '${orderID}', '${ADDRESS}', gen_random_uuid()::text, 'lnbcfake',
			'https://127.0.0.1/none', 10000, 100000, 'pending', NOW() + interval '10 minutes', NOW())
		RETURNING id`);
	return { orderID, orderNumber, paymentID };
}

function seedUncheckedOrderPayment() {
	const order = seedOrderPayment();
	sql(`UPDATE payments SET created_at = NOW() - interval '6 minutes' WHERE id = '${order.paymentID}'`);
	return order;
}

function enableSettings() {
	const at = new Date(Date.now() - 60_000).toISOString();
	sql(`INSERT INTO app_settings (key, value, updated_at) VALUES
		('bitcoin_address', '${ADDRESS}', NOW()),
		('bitcoin_address_at', '${at}', NOW()),
		('bitcoin_verified', '1', NOW()),
		('bitcoin_enabled', '1', NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()`);
}

function clearSettings() {
	sql(`DELETE FROM app_settings WHERE key LIKE 'bitcoin_%'`);
}

async function putReceipt(page, order) {
	await page.evaluate(`(() => {
		const key = 'goshop.receipts.v1';
		const old = JSON.parse(localStorage.getItem(key) || '[]');
		const receipt = {
			id: ${JSON.stringify(order.orderID)},
			order_number: ${order.orderNumber},
			amount: 10,
			subtotal: 10,
			tax: 0,
			item_count: 1,
			created_at: new Date().toISOString(),
			lines: [],
		};
		const rest = (Array.isArray(old) ? old : []).filter((entry) => entry && entry.id !== receipt.id);
		localStorage.setItem(key, JSON.stringify([receipt, ...rest]));
	})()`);
}

async function openReceipt(page, order) {
	await putReceipt(page, order);
	await page.navigate(`/account/receipts/${order.orderID}`);
	await page.waitFor('!!document.querySelector("#receipt-content h1")', 4000, 'receipt heading');
	await page.waitForText('Not paid, pay at the till', 4000);
}

async function startPayment(page, orderID) {
	await page.evaluate(`(() => {
		const box = document.createElement('div');
		box.id = 'bitcoin-pay';
		box.className = 'bitcoin-pay';
		document.getElementById('receipt-content').appendChild(box);
		htmx.ajax('POST', '/partials/orders/${orderID}/pay', { target: '#bitcoin-pay', swap: 'innerHTML' });
	})()`);
	await page.waitFor('!!document.querySelector("#bitcoin-pay .qr-code")', 4000, 'invoice QR');
	await page.waitFor('!!document.querySelector("#bitcoin-pay a[href^=\\"lightning:\\"]")', 4000, 'wallet link');
	await page.waitFor('!!document.querySelector("#bitcoin-pay [data-copy-text]")', 4000, 'copy button');
	await page.waitFor('!!document.querySelector("#bitcoin-pay #payment-status")', 4000, 'status poller');
}

async function startUncheckedPayment(page, orderID) {
	await page.evaluate(`(() => {
		const box = document.createElement('div');
		box.id = 'bitcoin-pay';
		box.className = 'bitcoin-pay';
		document.getElementById('receipt-content').appendChild(box);
		htmx.ajax('POST', '/partials/orders/${orderID}/pay', { target: '#bitcoin-pay', swap: 'innerHTML' });
	})()`);
	await page.waitFor('!!document.querySelector("#bitcoin-pay .payment-unchecked")', 6000, 'unchecked payment box');
}

function markPaid(order) {
	sql(`UPDATE payments SET status = 'paid', paid_at = NOW() WHERE id = '${order.paymentID}';
		UPDATE orders SET paid_at = NOW(), paid_sat = 10000 WHERE id = '${order.orderID}'`);
}

async function waitSavedReceiptPaid(page, orderID) {
	await page.waitFor(`(() => {
		const saved = JSON.parse(localStorage.getItem('goshop.receipts.v1') || '[]')
			.find((entry) => entry && entry.id === ${JSON.stringify(orderID)});
		return !!(saved && saved.paid === true);
	})()`, 4000, 'saved receipt marked paid');
}

async function assertPaidView(page, orderID) {
	await page.waitFor('!!document.querySelector("#bitcoin-pay .payment-paid")', 6000, 'paid payment box');
	await page.waitForText('Paid', 4000);
	await page.waitFor('(document.querySelector("#receipt-payment-status")?.innerText || "") === "Paid"', 4000, 'receipt status paid');
	await waitSavedReceiptPaid(page, orderID);
	const view = await page.evaluate(`(() => ({
		qr: !!document.querySelector('.qr-code'),
		wallet: !!document.querySelector('a[href^="lightning:"]'),
		copy: !!document.querySelector('[data-copy-text]'),
		unpaid: document.body.innerText.includes('Not paid'),
		paid: document.body.innerText.includes('Paid'),
	}))()`);
	assert.equal(view.qr, false, 'paid view has no QR code');
	assert.equal(view.wallet, false, 'paid view has no wallet link');
	assert.equal(view.copy, false, 'paid view has no copy button');
	assert.equal(view.unpaid, false, 'paid view has no unpaid text');
	assert.equal(view.paid, true, 'paid view says Paid');
}

async function paidTransition(page) {
	const order = seedOrderPayment();
	try {
		await openReceipt(page, order);
		enableSettings();
		await startPayment(page, order.orderID);
		assert.ok(await page.exists('#bitcoin-pay .qr-code'), 'invoice QR is shown');
		markPaid(order);
		await assertPaidView(page, order.orderID);
	} finally {
		clearSettings();
	}
}

async function expiredThenPaid(page) {
	const order = seedOrderPayment();
	try {
		await openReceipt(page, order);
		enableSettings();
		await startPayment(page, order.orderID);
		sql(`UPDATE payments SET created_at = NOW() - interval '5 minutes' WHERE id = '${order.paymentID}'`);
		await page.waitFor('!!document.querySelector("#bitcoin-pay .payment-expired")', 6000, 'expired payment box');
		await page.waitForText('Get a new code', 4000);
		const expiredView = await page.evaluate(`(() => ({
			qr: !!document.querySelector('.qr-code'),
			wallet: !!document.querySelector('a[href^="lightning:"]'),
			copy: !!document.querySelector('[data-copy-text]'),
			button: !!document.querySelector('#bitcoin-pay .payment-expired button'),
			late: !!document.querySelector('#bitcoin-pay .payment-waiting'),
		}))()`);
		assert.equal(expiredView.qr, false, 'expired view has no QR code');
		assert.equal(expiredView.wallet, false, 'expired view has no wallet link');
		assert.equal(expiredView.copy, false, 'expired view has no copy button');
		assert.equal(expiredView.button, true, 'expired view offers a new code');
		assert.equal(expiredView.late, true, 'expired view keeps checking while late');

		markPaid(order);
		await assertPaidView(page, order.orderID);
	} finally {
		clearSettings();
	}
}

async function uncheckedThenPaid(page) {
	const order = seedUncheckedOrderPayment();
	try {
		await openReceipt(page, order);
		enableSettings();
		await startUncheckedPayment(page, order.orderID);
		await page.waitFor('(document.querySelector("#receipt-payment-status")?.innerText || "").includes("Ask staff before paying again.")', 4000, 'receipt status unchecked');
		await page.waitFor('!!document.querySelector("#bitcoin-pay #payment-status")', 4000, 'late status poller');
		const uncheckedView = await page.evaluate(`(() => ({
			status: document.querySelector("#receipt-payment-status")?.innerText || "",
			qr: !!document.querySelector('.qr-code'),
			wallet: !!document.querySelector('a[href^="lightning:"]'),
			copy: !!document.querySelector('[data-copy-text]'),
			button: !!document.querySelector('#bitcoin-pay button'),
			late: !!document.querySelector('#bitcoin-pay .payment-waiting'),
		}))()`);
		assert.match(uncheckedView.status, /Ask staff before paying again/, 'receipt status warns before paying again');
		assert.doesNotMatch(uncheckedView.status, /Not paid, pay at the till/, 'receipt status does not say pay at the till');
		assert.equal(uncheckedView.qr, false, 'unchecked view has no QR code');
		assert.equal(uncheckedView.wallet, false, 'unchecked view has no wallet link');
		assert.equal(uncheckedView.copy, false, 'unchecked view has no copy button');
		assert.equal(uncheckedView.button, false, 'unchecked view offers no replacement code button');
		assert.equal(uncheckedView.late, true, 'unchecked view keeps late polling');

		markPaid(order);
		await assertPaidView(page, order.orderID);
	} finally {
		clearSettings();
	}
}

module.exports = { paidTransition, expiredThenPaid, uncheckedThenPaid };
