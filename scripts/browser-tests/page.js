// Page helpers on top of the minimal CDP client: navigation, waiting, forms,
// console-error collection and screenshots.
'use strict';
const fs = require('fs');
const path = require('path');
const { sleep, withTimeout } = require('./cdp');

class BrowserPage {
	constructor(cdp, baseURL, artifactDir) {
		this.cdp = cdp;
		this.baseURL = baseURL;
		this.artifactDir = artifactDir;
		this.errors = [];
		this.dialogs = [];
	}

	async init() {
		const c = this.cdp;
		await c.send('Page.enable');
		await c.send('Runtime.enable');
		await c.send('Log.enable');
		await c.send('Network.enable');
		c.on('Page.javascriptDialogOpening', (params) => {
			this.dialogs.push(params.message);
			c.send('Page.handleJavaScriptDialog', { accept: true }).catch(() => {});
		});
		c.on('Runtime.exceptionThrown', (params) => {
			const d = params.exceptionDetails || {};
			const text = d.exception && d.exception.description ? d.exception.description : (d.text || 'runtime exception');
			this.errors.push(`exception: ${text}`);
		});
		c.on('Runtime.consoleAPICalled', (params) => {
			if (params.type !== 'error') return;
			const text = (params.args || []).map((a) => (a.value !== undefined ? String(a.value) : (a.description || a.type))).join(' ');
			this.errors.push(`console.error: ${text}`);
		});
		c.on('Log.entryAdded', (params) => {
			const e = params.entry || {};
			// Chrome interventions (for example vibrate before a tap) are not
			// console errors or blocked scripts.
			if (e.source === 'intervention') return;
			if (e.level === 'error') this.errors.push(`log(${e.source}): ${e.text}`);
		});
		c.on('Network.loadingFailed', (params) => {
			if (params.errorText === 'net::ERR_ABORTED') return; // a navigation replaced by a redirect
			if (params.blockedReason) this.errors.push(`blocked request (${params.blockedReason}) type=${params.type}`);
			else this.errors.push(`request failed (${params.errorText}) type=${params.type}`);
		});
		c.on('Network.responseReceived', (params) => {
			const res = params.response || {};
			if (res.status >= 400 && (params.type === 'Script' || params.type === 'Stylesheet')) {
				this.errors.push(`${params.type} ${res.url} returned ${res.status}`);
			}
		});
	}

	resetErrors() {
		this.errors = [];
		this.dialogs = [];
	}

	assertNoErrors(label) {
		if (this.errors.length === 0) return;
		const list = [...new Set(this.errors)];
		this.errors = [];
		throw new Error(`${label}: ${list.join(' | ')}`);
	}

	async evaluate(expression) {
		const res = await this.cdp.send('Runtime.evaluate', {
			expression,
			awaitPromise: true,
			returnByValue: true,
			userGesture: true,
		});
		if (res.exceptionDetails) {
			const d = res.exceptionDetails;
			throw new Error(`evaluate failed: ${(d.exception && d.exception.description) || d.text}`);
		}
		return res.result ? res.result.value : undefined;
	}

	async waitFor(expression, timeout = 6000, label = expression) {
		const start = Date.now();
		while (Date.now() - start < timeout) {
			const ok = await this.evaluate(`(() => { try { return !!(${expression}); } catch (e) { return false; } })()`);
			if (ok) return;
			await sleep(50);
		}
		throw new Error(`timed out waiting for ${label}`);
	}

	waitForText(text, timeout = 6000) {
		return this.waitFor(`document.body && document.body.innerText.includes(${JSON.stringify(text)})`, timeout, `text ${JSON.stringify(text)}`);
	}

	waitForLocation(part, timeout = 6000) {
		return this.waitFor(`location.pathname.includes(${JSON.stringify(part)})`, timeout, `location ${part}`);
	}

	async navigate(pathOrUrl, opts = {}) {
		const url = pathOrUrl.startsWith('http') ? pathOrUrl : this.baseURL + pathOrUrl;
		let resolveLoad;
		const load = new Promise((resolve) => { resolveLoad = resolve; });
		const off = this.cdp.on('Page.loadEventFired', () => resolveLoad());
		try {
			const res = await this.cdp.send('Page.navigate', { url });
			if (res.errorText) throw new Error(`navigate ${url}: ${res.errorText}`);
			await withTimeout(load, opts.timeout || 8000, `loading ${url}`);
		} finally {
			off();
		}
		await sleep(opts.settle === undefined ? 80 : opts.settle);
	}

	async waitForNavigation(action, timeout = 8000) {
		let resolveLoad;
		const load = new Promise((resolve) => { resolveLoad = resolve; });
		const off = this.cdp.on('Page.loadEventFired', () => resolveLoad());
		try {
			await action();
			await withTimeout(load, timeout, 'waiting for page load');
		} finally {
			off();
		}
		await sleep(80);
	}

	async click(selector) {
		const script = `(() => {
			const el = document.querySelector(${JSON.stringify(selector)});
			if (!el) return false;
			el.click();
			return true;
		})()`;
		if (!(await this.evaluate(script))) throw new Error(`click: nothing matches ${selector}`);
	}

	async fill(selector, value) {
		const script = `(() => {
			const el = document.querySelector(${JSON.stringify(selector)});
			if (!el) return false;
			el.focus();
			let proto = HTMLInputElement.prototype;
			if (el instanceof HTMLTextAreaElement) proto = HTMLTextAreaElement.prototype;
			else if (el instanceof HTMLSelectElement) proto = HTMLSelectElement.prototype;
			const setter = Object.getOwnPropertyDescriptor(proto, 'value').set;
			setter.call(el, ${JSON.stringify(value)});
			el.dispatchEvent(new Event('input', { bubbles: true }));
			el.dispatchEvent(new Event('change', { bubbles: true }));
			return true;
		})()`;
		if (!(await this.evaluate(script))) throw new Error(`fill: nothing matches ${selector}`);
	}

	async check(selector) {
		const script = `(() => {
			const el = document.querySelector(${JSON.stringify(selector)});
			if (!el) return false;
			if (!el.checked) el.click();
			return el.checked;
		})()`;
		if (!(await this.evaluate(script))) throw new Error(`check: could not tick ${selector}`);
	}

	async text(selector) {
		return this.evaluate(`(() => { const el = document.querySelector(${JSON.stringify(selector)}); return el ? el.innerText : ''; })()`);
	}

	async exists(selector) {
		return this.evaluate(`!!document.querySelector(${JSON.stringify(selector)})`);
	}

	async setViewport(width, height = 800) {
		await this.cdp.send('Emulation.setDeviceMetricsOverride', {
			width, height, deviceScaleFactor: 1, mobile: width <= 480, screenWidth: width, screenHeight: height,
		});
	}

	async clearCookies() {
		await this.cdp.send('Network.clearBrowserCookies');
	}

	async screenshot(name) {
		try {
			fs.mkdirSync(this.artifactDir, { recursive: true });
			const res = await this.cdp.send('Page.captureScreenshot', { format: 'png' });
			const file = path.join(this.artifactDir, name.replace(/[^a-z0-9_.-]+/gi, '_') + '.png');
			fs.writeFileSync(file, Buffer.from(res.data, 'base64'));
			console.error(`  screenshot saved: ${file}`);
		} catch (err) {
			console.error(`  screenshot failed: ${err.message}`);
		}
	}
}

module.exports = { BrowserPage };
