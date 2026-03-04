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
