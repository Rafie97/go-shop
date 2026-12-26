// Loads static/js/store.js into a tiny fake DOM and checks that one checkout
// can only ever send one checkout key, which the server uses to store one order.
const test = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../../static/js/store.js'), 'utf8');

function makeEnv(reply, options = {}) {
  const data = new Map();
  const posts = [];
  const toasts = [];
  const clock = { now: 1_000_000 };
  const listeners = {};
  const localStorage = {
    getItem: (k) => (data.has(k) ? data.get(k) : null),
    setItem: (k, v) => data.set(k, String(v)),
    removeItem: (k) => data.delete(k),
  };
  const document = {
    readyState: 'complete',
    getElementById: (id) => (id === 'receipt-content' ? options.receiptContainer || null : null),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener: (type, fn) => { (listeners[type] = listeners[type] || []).push(fn); },
    body: { addEventListener() {} },
  };
  const window = {
    crypto: require('node:crypto').webcrypto,
    addEventListener() {},
    location: { href: '/cart' },
  };
  if (options.htmx) window.htmx = options.htmx;
  const context = vm.createContext({
    window, document, localStorage, console: { error() {}, warn() {} }, URLSearchParams, JSON,
    Date: { now: () => clock.now },
    confirm: () => true,
    showToast: (message, type) => toasts.push({ message, type }),
    fetch: (url, options) => {
      posts.push({ url, fields: new URLSearchParams(options.body) });
      return reply(posts.length);
    },
  });
  vm.runInContext(source, context);
  const run = (code) => vm.runInContext(code, context);
  run("writeCart([{ item_id: 'a', quantity: 1 }])");
  return { run, posts, toasts, clock, window };
}

const ok = { ok: true, json: async () => ({ id: 'order-1', order_number: 1001 }) };
const key = (post) => post.fields.get('checkout_key');

test('a double tap sends one request and saves one receipt', async () => {
  const env = makeEnv(async () => ok);
  await Promise.all([env.run('checkoutCart()'), env.run('checkoutCart()')]);
  assert.equal(env.posts.length, 1);
  assert.match(key(env.posts[0]), /^[0-9a-f-]{36}$/);
  assert.equal(env.run('readReceipts().length'), 1);
  assert.equal(env.run('readCart().length'), 0);
  assert.equal(env.window.location.href, '/account/receipts/order-1');
});

test('a retry after a lost response reuses the key', async () => {
  const env = makeEnv(async (n) => { if (n === 1) throw new Error('network'); return ok; });
  await env.run('checkoutCart()');
  assert.equal(env.run('readCart().length'), 1);
  await env.run('checkoutCart()');
  assert.equal(key(env.posts[0]), key(env.posts[1]));
});

test('a changed cart, a finished order and an old key each get a new key', async () => {
  const env = makeEnv(async (n) => { if (n !== 2) throw new Error('network'); return ok; });
  await env.run('checkoutCart()');
  env.run("addToCart('b')");
  await env.run('checkoutCart()');
  env.run("addToCart('b')");
  await env.run('checkoutCart()');
  env.clock.now += 16 * 60 * 1000;
  await env.run('checkoutCart()');
  assert.equal(new Set(env.posts.map(key)).size, 4);
});

test('a rendered receipt page lets htmx wire up the pay button', async () => {
  const processed = [];
  const container = { innerHTML: '' };
  const htmx = { process: (element) => processed.push(element) };
  const env = makeEnv(async () => ({
    ok: true,
    text: async () => '<button hx-post="/partials/orders/order-1/pay">Pay with bitcoin</button>',
  }), { receiptContainer: container, htmx });
  env.run("writeReceipts([{ id: 'order-1' }])");
  await env.run("renderReceiptPage('order-1')");
  assert.match(container.innerHTML, /Pay with bitcoin/);
  assert.deepEqual(processed, [container]);
});

test('the shopper sees the reason the server gives', async () => {
  const replies = [
    { ok: false, status: 429, json: async () => ({ error: 'Too many open orders' }) },
    { ok: false, status: 429, json: async () => { throw new SyntaxError('plain text'); } },
  ];
  const env = makeEnv(async (n) => replies[n - 1]);
  await env.run('checkoutCart()');
  await env.run('checkoutCart()');
  assert.equal(env.toasts.at(-2).message, 'Too many open orders');
  assert.match(env.toasts.at(-1).message, /Wait a minute/);
  assert.equal(env.run('readCart().length'), 1);
});
