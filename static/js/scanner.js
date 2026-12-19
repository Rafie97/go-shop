// Barcode Scanner using the native BarcodeDetector API, with a vendored ZXing
// fallback (@zxing/browser 0.2.1, global ZXingBrowser, static/js/zxing-browser.min.js).
let videoStream = null;
let zxingControls = null;
let scannerActive = true;
let lastScannedCode = null;
let scanCooldown = false;
let scanGeneration = 0;
let nativeScanning = false;

async function initScanner() {
  const video = document.getElementById('scanner-video');
  if (!video) return;

  // Starting a new scan page: tear down a stream/loop left from a previous
  // visit, and bump the generation so an earlier initScanner that is still
  // waiting on getUserMedia knows it is stale.
  stopScanner();
  const generation = scanGeneration;
  scannerActive = true;
  const toggleButton = document.getElementById('scanner-toggle');
  if (toggleButton) {
    toggleButton.textContent = 'Pause';
  }

  // getUserMedia only exists in a secure context (HTTPS or localhost).
  if (!window.isSecureContext) {
    showInsecureContext();
    return;
  }
  if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia) {
    showPermissionDenied();
    return;
  }

  let stream;
  try {
    stream = await navigator.mediaDevices.getUserMedia({
      video: {
        facingMode: 'environment',
        width: { ideal: 1280 },
        height: { ideal: 720 }
      }
    });
  } catch (err) {
    if (isStale(generation, video)) return;
    console.error('Camera access denied:', err);
    showPermissionDenied();
    return;
  }

  // The shopper may have left the scan page while the permission prompt was
  // open. Never attach (or leave running) a camera nobody is looking at.
  if (isStale(generation, video)) {
    stream.getTracks().forEach(track => track.stop());
    return;
  }

  videoStream = stream;
  video.srcObject = stream;

  try {
    if ('BarcodeDetector' in window) {
      initNativeScanner(video);
    } else {
      await loadZXing();
      if (isStale(generation, video)) {
        releaseStream(stream);
        return;
      }
      initZXingScanner(video);
    }
  } catch (err) {
    if (isStale(generation, video)) {
      releaseStream(stream);
      return;
    }
    console.error('Scanner library failed to load:', err);
    showScannerUnavailable();
  }
}

// releaseStream stops a stream that belongs to a page we left, even if no
// stopScanner ran (for example an htmx history restore).
function releaseStream(stream) {
  stream.getTracks().forEach(track => track.stop());
  if (videoStream === stream) {
    videoStream = null;
  }
}

// isStale reports whether an initScanner call has been superseded: the
// generation moved on (stopScanner or a newer initScanner ran) or its video
// element is no longer in the page.
function isStale(generation, video) {
  return generation !== scanGeneration || !video.isConnected ||
    document.getElementById('scanner-video') !== video;
}

function initNativeScanner(video) {
  const generation = scanGeneration;
  nativeScanning = true;
  const barcodeDetector = new BarcodeDetector({
    formats: ['ean_13', 'ean_8', 'upc_a', 'upc_e', 'code_128', 'code_39', 'qr_code']
  });

  async function scan() {
    // stopScanner() bumped the generation: this loop belongs to a page we left.
    if (generation !== scanGeneration) {
      return;
    }
    if (!scannerActive || scanCooldown) {
      requestAnimationFrame(scan);
      return;
    }

    try {
      const barcodes = await barcodeDetector.detect(video);
      if (generation !== scanGeneration) {
        return;
      }
      if (barcodes.length > 0) {
        handleScan(barcodes[0].rawValue);
      }
    } catch (err) {
      console.error('Scan error:', err);
    }

    if (generation !== scanGeneration) {
      return;
    }
    requestAnimationFrame(scan);
  }

  video.addEventListener('loadedmetadata', () => {
    if (generation === scanGeneration) {
      scan();
    }
  });
}

function loadZXing() {
  if (typeof ZXingBrowser !== 'undefined') {
    return Promise.resolve();
  }
  return new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = '/static/js/zxing-browser.min.js';
    script.onload = resolve;
    script.onerror = () => reject(new Error('Failed to load the barcode scanner library'));
    document.head.appendChild(script);
  });
}

function initZXingScanner(video) {
  if (typeof ZXingBrowser === 'undefined') {
    console.error('ZXing library not loaded');
    showScannerUnavailable();
    return;
  }

  const codeReader = new ZXingBrowser.BrowserMultiFormatReader();
  zxingControls = codeReader.decodeFromVideoElement(video, (result) => {
    if (result && scannerActive && !scanCooldown) {
      handleScan(result.getText());
    }
  });
}

function handleScan(barcode) {
  if (barcode === lastScannedCode) return;

  lastScannedCode = barcode;
  scanCooldown = true;

  // Haptic feedback if available
  if (navigator.vibrate) {
    navigator.vibrate(100);
  }

  // Fetch item details via HTMX
  htmx.ajax('GET', `/partials/scan-result?barcode=${encodeURIComponent(barcode)}`, {
    target: '#scan-result',
    swap: 'innerHTML'
  });

  // Reset cooldown after 2 seconds
  setTimeout(() => {
    scanCooldown = false;
    lastScannedCode = null;
  }, 2000);
}

function toggleScanner() {
  scannerActive = !scannerActive;
  const btn = document.getElementById('scanner-toggle');
  if (btn) {
    btn.textContent = scannerActive ? 'Pause' : 'Resume';
  }
}

function stopScanner() {
  // Invalidates any requestAnimationFrame loop from the previous scan page.
  scanGeneration++;
  nativeScanning = false;

  if (zxingControls) {
    try {
      zxingControls.stop();
    } catch (err) {
      console.warn('go-shop: stopping scanner controls failed', err);
    }
    zxingControls = null;
  }
  if (videoStream) {
    videoStream.getTracks().forEach(track => track.stop());
    videoStream = null;
  }
  const video = document.getElementById('scanner-video');
  if (video && video.srcObject) {
    video.srcObject = null;
  }
}

function showInsecureContext() {
  const container = document.getElementById('scan-result');
  if (!container) return;
  container.innerHTML = `
    <div class="scan-error">
      <h3>Camera needs HTTPS</h3>
      <p>Barcode scanning needs a secure connection. Open the shop using its HTTPS address (the link shown on the Connect page) and try again.</p>
    </div>
  `;
}

function showPermissionDenied() {
  const container = document.getElementById('scan-result');
  if (container) {
    container.innerHTML = `
      <div class="scan-error">
        <h3>Camera Access Required</h3>
        <p>Please enable camera access to scan barcodes.</p>
        <button class="btn btn-primary" data-retry-camera>
          Enable Camera
        </button>
      </div>
    `;
  }
}

function showScannerUnavailable() {
  const container = document.getElementById('scan-result');
  if (container) {
    container.innerHTML = `
      <div class="scan-error">
        <h3>Scanner unavailable</h3>
        <p>Could not load the barcode scanner. Reload the page and check the device camera permissions.</p>
        <button class="btn btn-primary" data-retry-camera>
          Try again
        </button>
      </div>
    `;
  }
}

function requestCameraPermission() {
  initScanner();
}

document.addEventListener('click', (event) => {
  const target = event.target;
  if (!target || typeof target.closest !== 'function') return;
  if (target.closest('[data-retry-camera]')) {
    requestCameraPermission();
    return;
  }
  if (target.closest('[data-scanner-toggle]')) {
    toggleScanner();
  }
});

// Initialize scanner when page loads
document.addEventListener('DOMContentLoaded', initScanner);

// Clean up when navigating away
window.addEventListener('beforeunload', stopScanner);

// Re-initialize when HTMX swaps content
document.body.addEventListener('htmx:afterSwap', (event) => {
  if (event.detail.target.id === 'main-content') {
    const scanPage = document.querySelector('.scan-page');
    if (scanPage) {
      initScanner();
    } else {
      stopScanner();
    }
  }
});
