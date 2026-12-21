// Shopper flows: fake-camera scan, map search, cart checkout, wishlists and a
// review.
'use strict';
const assert = require('node:assert/strict');

async function shopperScan(page, state) {
	await page.navigate('/scan');
	await page.waitFor('!!document.querySelector("#scanner-video")', 4000, 'scanner video');
	await page.waitFor('!!document.querySelector(".scan-result-item")', 8000, 'barcode scan result');
	const result = await page.text('.scan-result-item');
	assert.ok(result.includes('Green Apples'), 'scan result shows the item');
	await page.click('.scan-result-item [data-add-to-cart]');
	const cart = await page.evaluate(`JSON.parse(localStorage.getItem('goshop.cart.v1') || '[]')`);
	assert.ok(cart.some((line) => line.item_id === state.itemId), 'scanned item is in the cart');
}

async function seedMap(page, itemId) {
	const result = await page.evaluate(`fetch('/admin/map', {
		method: 'PUT',
		headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
		body: 'map_data=' + encodeURIComponent(JSON.stringify({
			width: 5, height: 5, walls: [],
			aisles: [{ x: 1, y: 1, item_ids: [${JSON.stringify(itemId)}] }]
		}))
	}).then(r => r.text())`);
	assert.match(result, /Map saved successfully/);
}

async function shopperSearchCartReceipt(page, state) {
	await seedMap(page, state.itemId);

	await page.navigate('/map');
	await page.waitFor('!!document.querySelector("#map-search")', 4000, 'map search');
	await page.fill('#map-search', 'Green');
	await page.waitFor('!!document.querySelector(".map-search-row")', 5000, 'map search results');
	assert.ok((await page.text('.map-search-row')).includes('Green Apples'), 'map search finds the item');
	assert.ok(await page.exists('.map-cell.highlight'), 'map highlights the aisle');

	await page.navigate('/cart');
	await page.waitFor('!!document.querySelector(".cart-summary")', 5000, 'cart summary');
	await page.waitForText('Green Apples');
	await page.click('[data-cart-inc]');
	await page.waitForText('$5.00');

	await page.waitForNavigation(() => page.evaluate(`(() => {
		const btn = document.querySelector('[data-cart-checkout]');
		if (!btn) return false;
		btn.click();
		btn.click();
		return true;
	})()`), 9000);
	await page.waitForLocation('/account/receipts/');
	await page.waitForText('Not paid, pay at the till');
	await page.waitForText('Green Apples');
	assert.ok(
		page.dialogs.some((message) => message.includes('Place this order?')),
		'checkout asked for confirmation'
	);

	const info = await page.evaluate(`(() => {
		const receipts = JSON.parse(localStorage.getItem('goshop.receipts.v1') || '[]');
		const heading = document.querySelector('#receipt-content h1');
		return { count: receipts.length, id: receipts[0] && receipts[0].id, heading: heading ? heading.innerText : '' };
	})()`);
	assert.equal(info.count, 1, 'double tap stored one receipt');
	assert.ok(info.id, 'receipt has an order id');
	state.orderId = info.id;
	const match = /Order #(\d+)/.exec(info.heading);
	assert.ok(match, `receipt heading has an order number (got ${info.heading})`);
	state.orderNumber = match[0];
}

async function shopperWishlist(page, state) {
	await page.navigate(`/item/${state.itemId}`);
	await page.waitFor('!!document.querySelector("[data-wishlist-open]")', 4000, 'wishlist button');
	await page.click('[data-wishlist-open]');
	await page.waitFor('!!document.querySelector(\'[data-picker-item] input[name="name"]\')', 4000, 'wishlist picker');
	await page.fill('[data-picker-item] input[name="name"]', 'Groceries');
	await page.evaluate(`document.querySelector('[data-wishlist-create-from-picker]').requestSubmit()`);
	await page.waitForText('Groceries', 4000);

	await page.navigate('/account/wishlists');
	await page.waitFor('!!document.querySelector(".wishlist-row")', 4000, 'wishlist row');
	assert.ok((await page.text('.wishlist-row')).includes('Groceries'), 'wishlist is listed');
	await page.click('.wishlist-row a');
	await page.waitForText('Green Apples', 4000);
}

async function shopperReview(page, state) {
	await page.navigate(`/item/${state.itemId}`);
	await page.waitFor('!!document.querySelector(".review-form")', 5000, 'review form');
	await page.fill('#review-name', 'Mia');
	await page.click('.review-form input[name="rating"][value="5"]');
	await page.fill('.review-form textarea[name="text"]', 'Camera apples are great');
	await page.click('.review-form button[type="submit"]');
	await page.waitFor('!!document.querySelector(".review-pending")', 5000, 'pending review');
	const pending = await page.text('.review-pending');
	assert.ok(pending.includes('WAITING FOR APPROVAL'), 'review waits for approval');
	assert.ok(pending.includes('Camera apples are great'), 'author sees the review text');
}

module.exports = { shopperScan, shopperSearchCartReceipt, shopperWishlist, shopperReview };
