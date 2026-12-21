// Checks every page at phone, tablet and desktop widths: nothing wider than the
// screen, no console errors or blocked scripts, and on phones no button under
// 40 pixels tall.
'use strict';

const widths = [320, 360, 768, 1280];

function pageList(itemId) {
	return [
		'/scan', '/promo', '/promo/all', '/map', '/cart', '/account',
		'/account/wishlists', '/account/receipts', `/item/${itemId}`, '/connect',
		'/reset-owner',
		'/admin/login', '/admin/dashboard', '/admin/inventory', '/admin/promos',
		'/admin/map', '/admin/recipes', '/admin/orders', '/admin/reviews',
		'/admin/users', '/admin/roles', '/admin/activity', '/admin/preview',
		'/admin/authenticator', '/admin/bitcoin', '/admin/password',
	];
}

async function measure(page) {
	return page.evaluate(`(() => {
		const overflow = document.documentElement.scrollWidth - window.innerWidth;
		const tooSmall = [];
		if (window.innerWidth <= 360) {
			const seen = new Set();
			const nodes = document.querySelectorAll('button, .btn, input[type="submit"], input[type="button"]');
			for (const el of nodes) {
				if (seen.has(el)) continue;
				seen.add(el);
				const rect = el.getBoundingClientRect();
				const style = getComputedStyle(el);
				if (style.display === 'none' || style.visibility === 'hidden' || rect.width === 0 || rect.height === 0) continue;
				if (rect.height < 39.5) {
					const label = (el.innerText || el.value || el.getAttribute('aria-label') || el.tagName).trim().replace(/\\s+/g, ' ').slice(0, 40);
					tooSmall.push(label + ' (' + rect.height.toFixed(1) + 'px)');
				}
			}
		}
		return { overflow, tooSmall };
	})()`);
}

async function runResponsive(page, state, runCheck) {
	const pages = pageList(state.itemId);
	for (const width of widths) {
		await page.setViewport(width, width >= 768 ? 900 : 800);
		for (const path of pages) {
			const label = `page ${path} at ${width}px`;
			const shot = `responsive-${width}-${path.replace(/[^a-z0-9]+/gi, '_')}`;
			await runCheck(label, async () => {
				page.resetErrors();
				await page.navigate(path, { settle: 150 });
				const result = await measure(page);
				if (result.overflow > 1) {
					throw new Error(`page is ${result.overflow}px wider than the ${width}px screen`);
				}
				if (result.tooSmall.length > 0) {
					throw new Error(`controls under 40px tall: ${result.tooSmall.join('; ')}`);
				}
				page.assertNoErrors(label);
			}, shot);
		}
	}
}

module.exports = { runResponsive };
