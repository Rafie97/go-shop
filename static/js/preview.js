// Device Preview JavaScript

function setOrientation(orientation) {
  const frame = document.getElementById('device-frame');
  const portraitBtn = document.getElementById('btn-portrait');
  const landscapeBtn = document.getElementById('btn-landscape');

  if (orientation === 'landscape') {
    frame.classList.add('landscape');
    // Swap width and height
    const width = frame.dataset.width || frame.style.width.replace('px', '');
    const height = frame.dataset.height || frame.style.height.replace('px', '');
    frame.style.width = height + 'px';
    frame.style.height = width + 'px';
    portraitBtn.classList.remove('active');
    landscapeBtn.classList.add('active');
  } else {
    frame.classList.remove('landscape');
    const width = frame.dataset.width || frame.style.height.replace('px', '');
    const height = frame.dataset.height || frame.style.width.replace('px', '');
    frame.style.width = width + 'px';
    frame.style.height = height + 'px';
    portraitBtn.classList.add('active');
    landscapeBtn.classList.remove('active');
  }
}

function setZoom(value) {
  const frame = document.getElementById('device-frame');
  const valueDisplay = document.getElementById('zoom-value');

  frame.style.transform = `scale(${value / 100})`;
  valueDisplay.textContent = `${value}%`;
}

// Reload iframe when URL changes
function reloadPreview() {
  const iframe = document.getElementById('preview-iframe');
  if (iframe) {
    iframe.src = iframe.src;
  }
}

function selectDevice(id, width, height, hasNotch, hasHomeBar) {
  const frame = document.getElementById('device-frame');
  const notch = document.getElementById('device-notch');
  const homeBar = document.getElementById('device-home-bar');

  // Update active button
  document.querySelectorAll('.device-btn').forEach(btn => {
    btn.classList.toggle('active', btn.dataset.device === id);
  });

  // Store dimensions
  frame.dataset.width = width;
  frame.dataset.height = height;

  // Apply dimensions (respecting orientation)
  const isLandscape = frame.classList.contains('landscape');
  if (isLandscape) {
    frame.style.width = height + 'px';
    frame.style.height = width + 'px';
  } else {
    frame.style.width = width + 'px';
    frame.style.height = height + 'px';
  }

  // Toggle notch/home bar
  notch.style.display = hasNotch ? 'block' : 'none';
  homeBar.style.display = hasHomeBar ? 'block' : 'none';
}

// Wire the controls with listeners instead of inline event handlers.
document.querySelectorAll('.device-btn').forEach((btn) => {
  btn.addEventListener('click', () => {
    selectDevice(
      btn.dataset.device,
      Number(btn.dataset.width),
      Number(btn.dataset.height),
      btn.dataset.notch === 'true',
      btn.dataset.homeBar === 'true'
    );
  });
});

const portraitBtn = document.getElementById('btn-portrait');
if (portraitBtn) portraitBtn.addEventListener('click', () => setOrientation('portrait'));
const landscapeBtn = document.getElementById('btn-landscape');
if (landscapeBtn) landscapeBtn.addEventListener('click', () => setOrientation('landscape'));
const zoomSlider = document.getElementById('zoom-slider');
if (zoomSlider) zoomSlider.addEventListener('input', () => setZoom(zoomSlider.value));
