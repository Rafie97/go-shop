// Run with: node --test scripts/js-tests/
// Loads static/js/scanner.js into a tiny fake DOM and checks the camera
// lifecycle, which the Go tests cannot exercise.
const test = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const source = fs.readFileSync(path.join(__dirname, '../../static/js/scanner.js'), 'utf8');

function makeEnv() {
  const listeners = {};
  const elements = {};
  const pending = [];
  const tracks = [];

  function makeVideo() {
    return { id: 'scanner-video', isConnected: true, srcObject: null, addEventListener() {} };
  }
  function makeStream() {
    const track = { stopped: false, stop() { this.stopped = true; } };
    tracks.push(track);
    return { getTracks: () => [track] };
  }

  let loadScript = null;
  const document = {
    getElementById: (id) => elements[id] || null,
    querySelector: () => null,
    addEventListener: (type, fn) => { (listeners[type] = listeners[type] || []).push(fn); },
    createElement: () => ({}),
    head: { appendChild(script) { loadScript = script; } },
    body: { addEventListener() {} },
  };
  const window = {
    isSecureContext: true,
    addEventListener() {},
    BarcodeDetector: function () { this.detect = async () => []; },
  };
  const navigator = {
    mediaDevices: {
      getUserMedia: () => new Promise((resolve) => pending.push(() => resolve(makeStream()))),
    },
  };
  const ctx = {
    document, window, navigator, console,
    requestAnimationFrame() {}, setTimeout, htmx: { ajax() {} },
    BarcodeDetector: window.BarcodeDetector,
  };
  vm.createContext(ctx);
  // Top-level let/const stay script-scoped; expose what the tests need.
  vm.runInContext(source + '\nthis.__scanner = { initScanner, stopScanner, state: () => ({ videoStream }) };', ctx);

  return {
    api: ctx.__scanner,
    elements, pending, tracks, makeVideo,
    grant: () => pending.shift()(),
    disableNative: () => { delete window.BarcodeDetector; delete ctx.BarcodeDetector; },
    finishLoad: () => {
      ctx.ZXingBrowser = { BrowserMultiFormatReader: function () { this.decodeFromVideoElement = () => ({ stop() {} }); } };
      loadScript.onload();
    },
  };
}

const flush = () => new Promise((r) => setImmediate(r));

test('leaving the scan page during the permission prompt stops the camera', async () => {
  const env = makeEnv();
  const video = env.makeVideo();
  env.elements['scanner-video'] = video;

  const run = env.api.initScanner();
  // The shopper navigates away before answering the prompt.
  env.api.stopScanner();
  video.isConnected = false;
  delete env.elements['scanner-video'];

  env.grant();
  await run;
  await flush();

  assert.strictEqual(env.tracks.length, 1);
  assert.strictEqual(env.tracks[0].stopped, true, 'late stream must be stopped');
  assert.strictEqual(video.srcObject, null, 'late stream must not be attached');
  assert.strictEqual(env.api.state().videoStream, null);
});

test('a second initScanner supersedes one still waiting for permission', async () => {
  const env = makeEnv();
  const first = env.makeVideo();
  env.elements['scanner-video'] = first;
  const run1 = env.api.initScanner();

  // HTMX swaps in a fresh scan page before the first prompt resolves.
  first.isConnected = false;
  const second = env.makeVideo();
  env.elements['scanner-video'] = second;
  const run2 = env.api.initScanner();

  env.grant(); // first request resolves late
  env.grant(); // second request
  await Promise.all([run1, run2]);
  await flush();

  assert.strictEqual(env.tracks[0].stopped, true, 'stale stream stopped');
  assert.strictEqual(env.tracks[1].stopped, false, 'current stream keeps running');
  assert.strictEqual(first.srcObject, null);
  assert.ok(second.srcObject, 'current page shows the camera');
});

test('stopScanner stops an attached stream', async () => {
  const env = makeEnv();
  const video = env.makeVideo();
  env.elements['scanner-video'] = video;
  const run = env.api.initScanner();
  env.grant();
  await run;
  assert.ok(video.srcObject);
  env.api.stopScanner();
  assert.strictEqual(env.tracks[0].stopped, true);
  assert.strictEqual(video.srcObject, null);
});

test('a stale ZXing load releases the stream even without stopScanner', async () => {
  const env = makeEnv();
  // No BarcodeDetector: the ZXing path loads its library first.
  const video = env.makeVideo();
  env.elements['scanner-video'] = video;
  env.disableNative();
  const run = env.api.initScanner();
  env.grant();
  await flush();
  // The page goes away (history restore) without stopScanner running.
  video.isConnected = false;
  delete env.elements['scanner-video'];
  env.finishLoad();
  await run;
  assert.strictEqual(env.tracks[0].stopped, true);
  assert.strictEqual(env.api.state().videoStream, null);
});
