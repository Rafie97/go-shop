// Main application JavaScript

// Toast notification handler
document.body.addEventListener('showToast', (event) => {
  const { message, type } = event.detail;
  showToast(message, type);
});

function showToast(message, type = 'success') {
  const container = document.getElementById('toast-container') || createToastContainer();

  const toast = document.createElement('div');
  toast.className = `toast toast-${type}`;

  const text = document.createElement('span');
  text.className = 'toast-message';
  text.textContent = message;

  const close = document.createElement('button');
  close.className = 'toast-close';
  close.type = 'button';
  close.setAttribute('data-dismiss-toast', '');
  close.setAttribute('aria-label', 'Dismiss');
  close.textContent = '\u00d7';

  toast.appendChild(text);
  toast.appendChild(close);
  container.appendChild(toast);

  // Auto-remove after 3 seconds
  setTimeout(() => {
    toast.remove();
  }, 3000);
}

// Toasts are dismissed via a data attribute so no inline event handlers (which
// the Content-Security-Policy blocks) are needed.
document.addEventListener('click', (event) => {
  const target = event.target;
  if (!target || typeof target.closest !== 'function') return;
  const dismiss = target.closest('[data-dismiss-toast]');
  if (dismiss) {
    const toast = dismiss.closest('.toast');
    if (toast) toast.remove();
  }
});

// Generic delegated actions for controls that must not use inline handlers.
document.addEventListener('click', (event) => {
  const target = event.target;
  if (!target || typeof target.closest !== 'function') return;

  const clear = target.closest('[data-clear-target]');
  if (clear) {
    const el = document.getElementById(clear.dataset.clearTarget);
    if (el) el.innerHTML = '';
    return;
  }

  const modalClose = target.closest('[data-close-modal]');
  if (modalClose) {
    closeModal(modalClose.dataset.closeModal);
  }
});

function closeModal(id) {
  const modal = document.getElementById(id);
  if (modal) modal.setAttribute('aria-hidden', 'true');
}

function openModal(id) {
  const modal = document.getElementById(id);
  if (modal) modal.setAttribute('aria-hidden', 'false');
}

function createToastContainer() {
  const container = document.createElement('div');
  container.id = 'toast-container';
  container.style.cssText = `
    position: fixed;
    top: 1rem;
    right: 1rem;
    z-index: 1000;
    display: flex;
    flex-direction: column;
    gap: 0.5rem;
  `;
  document.body.appendChild(container);
  return container;
}

// Copy data-cols / data-rows attributes into CSS variables so grids render.
function applyGridVars(root = document) {
  root.querySelectorAll('[data-cols][data-rows]').forEach((el) => {
    el.style.setProperty('--cols', el.dataset.cols);
    el.style.setProperty('--rows', el.dataset.rows);
  });
}

// Fit the customer store map inside its canvas so the whole map is visible:
// every cell gets the largest square size that fits both width and height.
function fitMapGrid() {
  const grid = document.querySelector('.map-grid');
  if (!grid) return;

  const container = grid.parentElement;
  const cols = parseInt(grid.dataset.cols, 10);
  const rows = parseInt(grid.dataset.rows, 10);
  if (!container || !cols || !rows) return;

  const gap = 2; // must match the .map-grid gap in app.css
  const availableWidth = container.clientWidth;
  const availableHeight = container.clientHeight;
  if (availableWidth <= 0 || availableHeight <= 0) return;

  const cell = Math.floor(Math.min(
    (availableWidth - gap * (cols - 1)) / cols,
    (availableHeight - gap * (rows - 1)) / rows
  ));
  grid.style.setProperty('--cell', Math.max(cell, 4) + 'px');
}

function setupMapGrid() {
  const grid = document.querySelector('.map-grid');
  if (!grid) return;

  fitMapGrid();

  const container = grid.parentElement;
  if (container && 'ResizeObserver' in window && !container.dataset.mapObserved) {
    container.dataset.mapObserved = 'true';
    new ResizeObserver(() => fitMapGrid()).observe(container);
  }
}

window.addEventListener('resize', fitMapGrid);

// updatePaymentClocks rewrites the countdown text of every visible payment box
// from the seconds left stored when it was rendered.
function updatePaymentClocks() {
  document.querySelectorAll('[data-payment-countdown]').forEach((box) => {
    const clock = box.querySelector('[data-payment-clock]');
    if (!clock) return;
    let left = Number(box.dataset.paymentCountdown || '0');
    if (!Number.isFinite(left)) left = 0;
    if (left > 0) {
      left -= 1;
      box.dataset.paymentCountdown = String(left);
    }
    clock.textContent = Math.floor(left / 60) + ':' + String(left % 60).padStart(2, '0');
  });
}

// markReceiptPaid sets paid=true on the browser's saved receipt so the
// receipts list and a reload keep showing "Paid".
function markReceiptPaid(orderID) {
  if (typeof GOSHOP_KEYS === 'undefined' || !orderID) return;
  try {
    const receipts = JSON.parse(localStorage.getItem(GOSHOP_KEYS.receipts) || '[]');
    if (!Array.isArray(receipts)) return;
    let changed = false;
    receipts.forEach((receipt) => {
      if (receipt && receipt.id === orderID && !receipt.paid) {
        receipt.paid = true;
        changed = true;
      }
    });
    if (changed) localStorage.setItem(GOSHOP_KEYS.receipts, JSON.stringify(receipts));
  } catch (err) {
    console.warn('go-shop: could not mark receipt paid', err);
  }
}

document.body.addEventListener('htmx:afterSwap', (event) => {
  const elt = event.detail && event.detail.elt;
  if (!elt || typeof elt.querySelectorAll !== 'function') return;
  const paid = elt.querySelectorAll('[data-receipt-paid]');
  if (elt.matches && elt.matches('[data-receipt-paid]')) markReceiptPaid(elt.dataset.receiptPaid);
  paid.forEach((node) => markReceiptPaid(node.dataset.receiptPaid));
  updatePaymentClocks();
});

document.addEventListener('DOMContentLoaded', () => {
  applyGridVars();
  setupMapGrid();

  // Shopper payment bits: copy the invoice, run the countdown, and mark a
  // saved receipt paid when the payment partial says so.
  document.addEventListener('click', (event) => {
    const copy = event.target && event.target.closest && event.target.closest('[data-copy-text]');
    if (!copy) return;
    const text = copy.dataset.copyText || '';
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(() => showToast('Invoice copied', 'success'));
    }
  });
  window.setInterval(updatePaymentClocks, 1000);
  updatePaymentClocks();

  // The reset-owner token travels in the URL fragment; copy it into the form
  // so it never reaches the request log, then tidy the address bar.
  const resetToken = document.getElementById('reset-token');
  if (resetToken && window.location.hash.length > 1) {
    resetToken.value = decodeURIComponent(window.location.hash.slice(1));
    if (window.history && window.history.replaceState) {
      window.history.replaceState(null, '', window.location.pathname);
    }
  }
});

// HTMX event handlers
document.body.addEventListener('htmx:beforeSwap', (event) => {
  // Handle loading states
  event.detail.target.classList.add('htmx-loading');
});

document.body.addEventListener('htmx:afterSwap', (event) => {
  event.detail.target.classList.remove('htmx-loading');
  applyGridVars(event.detail.target);
  setupMapGrid();

  if (event.detail.target.id === 'map-search-results') {
    document.querySelectorAll('.map-cell.highlight').forEach((cell) => {
      cell.classList.remove('highlight');
    });

    const holder = event.detail.target.querySelector('[data-highlight]');
    if (holder && holder.dataset.highlight) {
      holder.dataset.highlight.split(';').forEach((pair) => {
        const [x, y] = pair.split(',');
        const cell = document.querySelector(`.map-cell[data-x="${x}"][data-y="${y}"]`);
        if (cell) {
          cell.classList.add('highlight');
        }
      });
    }
  }
});

// Handle HTMX errors
document.body.addEventListener('htmx:responseError', (event) => {
  showToast('An error occurred. Please try again.', 'error');
});

// Handle form validation
document.body.addEventListener('htmx:validation:validate', (event) => {
  const form = event.detail.elt;
  const password = form.querySelector('input[name="password"]');
  const confirm = form.querySelector('input[name="confirm_password"]');

  if (password && confirm && password.value !== confirm.value) {
    confirm.setCustomValidity('Passwords do not match');
    event.preventDefault();
  }
});

// Handle offline state
window.addEventListener('online', () => {
  showToast('Back online', 'success');
});

window.addEventListener('offline', () => {
  showToast('You are offline', 'warning');
});
