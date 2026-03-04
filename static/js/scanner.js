// Barcode Scanner using native BarcodeDetector API with ZXing fallback
let videoStream = null;
let scannerActive = true;
let lastScannedCode = null;
let scanCooldown = false;

async function initScanner() {
  const video = document.getElementById('scanner-video');
  if (!video) return;

  try {
    // Request camera access
    const stream = await navigator.mediaDevices.getUserMedia({
      video: {
        facingMode: 'environment',
        width: { ideal: 1280 },
        height: { ideal: 720 }
      }
    });

    videoStream = stream;
    video.srcObject = stream;

    // Check for native BarcodeDetector support
    if ('BarcodeDetector' in window) {
      initNativeScanner(video);
    } else {
      // Load ZXing as fallback
      await loadZXing();
      initZXingScanner(video);
    }
  } catch (err) {
    console.error('Camera access denied:', err);
    showPermissionDenied();
  }
}

function initNativeScanner(video) {
  const barcodeDetector = new BarcodeDetector({
    formats: ['ean_13', 'ean_8', 'upc_a', 'upc_e', 'code_128', 'code_39', 'qr_code']
  });

  async function scan() {
    if (!scannerActive || scanCooldown) {
      requestAnimationFrame(scan);
      return;
    }

    try {
      const barcodes = await barcodeDetector.detect(video);
      if (barcodes.length > 0) {
        handleScan(barcodes[0].rawValue);
      }
    } catch (err) {
      console.error('Scan error:', err);
    }

    requestAnimationFrame(scan);
  }

  video.addEventListener('loadedmetadata', () => {
    scan();
  });
}

async function loadZXing() {
  // Dynamically load ZXing library
  return new Promise((resolve, reject) => {
    const script = document.createElement('script');
    script.src = 'https://unpkg.com/@aspect-ratio/zxing-browser@latest/umd/index.min.js';
    script.onload = resolve;
    script.onerror = () => {
      // Try alternative CDN
      const altScript = document.createElement('script');
      altScript.src = '/static/js/zxing.min.js';
      altScript.onload = resolve;
      altScript.onerror = reject;
      document.head.appendChild(altScript);
    };
    document.head.appendChild(script);
  });
}

function initZXingScanner(video) {
  if (typeof ZXing === 'undefined') {
    console.error('ZXing library not loaded');
    return;
  }

  const codeReader = new ZXing.BrowserMultiFormatReader();

  codeReader.decodeFromVideoElement(video, (result, err) => {
    if (result && !scanCooldown) {
      handleScan(result.text);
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
  if (videoStream) {
    videoStream.getTracks().forEach(track => track.stop());
    videoStream = null;
  }
}

function showPermissionDenied() {
  const container = document.getElementById('scan-result');
  if (container) {
    container.innerHTML = `
      <div class="scan-error">
        <h3>Camera Access Required</h3>
        <p>Please enable camera access to scan barcodes.</p>
        <button class="btn btn-primary" onclick="requestCameraPermission()">
          Enable Camera
        </button>
      </div>
    `;
  }
}

function requestCameraPermission() {
  initScanner();
}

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
