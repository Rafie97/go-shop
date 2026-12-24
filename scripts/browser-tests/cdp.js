// Minimal Chrome DevTools Protocol client built only on Node's WebSocket and
// fetch. No npm packages.
'use strict';

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function withTimeout(promise, ms, label) {
	let timer;
	const timeout = new Promise((_, reject) => {
		timer = setTimeout(() => reject(new Error(`timed out after ${ms}ms: ${label}`)), ms);
	});
	return Promise.race([promise, timeout]).finally(() => clearTimeout(timer));
}

class CDP {
	constructor(ws) {
		this.ws = ws;
		this.nextId = 1;
		this.pending = new Map();
		this.listeners = new Map();
		ws.addEventListener('message', (event) => this.onMessage(event.data));
		ws.addEventListener('close', () => {
			for (const entry of this.pending.values()) entry.reject(new Error('CDP connection closed'));
			this.pending.clear();
		});
	}

	onMessage(data) {
		const msg = JSON.parse(data);
		if (msg.id) {
			const entry = this.pending.get(msg.id);
			if (!entry) return;
			this.pending.delete(msg.id);
			if (msg.error) entry.reject(new Error(`${entry.method}: ${msg.error.message}`));
			else entry.resolve(msg.result);
			return;
		}
		const set = this.listeners.get(msg.method);
		if (set) for (const fn of [...set]) fn(msg.params);
	}

	on(method, fn) {
		if (!this.listeners.has(method)) this.listeners.set(method, new Set());
		this.listeners.get(method).add(fn);
		return () => this.listeners.get(method).delete(fn);
	}

	send(method, params = {}) {
		const id = this.nextId++;
		return new Promise((resolve, reject) => {
			this.pending.set(id, { resolve, reject, method });
			this.ws.send(JSON.stringify({ id, method, params }));
		});
	}

	close() {
		this.ws.close();
	}
}

async function connectCDP(host, port) {
	const base = `http://${host}:${port}`;
	const targets = await (await fetch(`${base}/json/list`)).json();
	let target = targets.find((t) => t.type === 'page');
	if (!target) {
		const res = await fetch(`${base}/json/new?about:blank`, { method: 'PUT' });
		target = await res.json();
	}
	const ws = new WebSocket(target.webSocketDebuggerUrl);
	await new Promise((resolve, reject) => {
		ws.addEventListener('open', () => resolve(), { once: true });
		ws.addEventListener('error', () => reject(new Error('CDP WebSocket failed to connect')), { once: true });
	});
	return new CDP(ws);
}

module.exports = { connectCDP, CDP, withTimeout, sleep };
