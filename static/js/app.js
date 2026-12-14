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
  toast.innerHTML = `
    <span class="toast-message">${message}</span>
    <button class="toast-close" onclick="this.parentElement.remove()">&times;</button>
  `;

  container.appendChild(toast);

  // Auto-remove after 3 seconds
  setTimeout(() => {
    toast.remove();
  }, 3000);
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

document.addEventListener('DOMContentLoaded', () => applyGridVars());

// HTMX event handlers
document.body.addEventListener('htmx:beforeSwap', (event) => {
  // Handle loading states
  event.detail.target.classList.add('htmx-loading');
});

document.body.addEventListener('htmx:afterSwap', (event) => {
  event.detail.target.classList.remove('htmx-loading');
  applyGridVars(event.detail.target);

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

// Service Worker registration for PWA
if ('serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    navigator.serviceWorker.register('/static/js/sw.js')
      .then((registration) => {
        console.log('SW registered:', registration.scope);
      })
      .catch((error) => {
        console.log('SW registration failed:', error);
      });
  });
}

// Handle offline state
window.addEventListener('online', () => {
  showToast('Back online', 'success');
});

window.addEventListener('offline', () => {
  showToast('You are offline', 'warning');
});
