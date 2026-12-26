// Guest-mode local store for go-shop.
//
// Cart, wishlists and receipts live in this browser's localStorage. The server
// only prices carts and renders HTML fragments from the state sent here.
// Clearing site data removes everything; there is no account and no sync.

const GOSHOP_KEYS = {
  cart: 'goshop.cart.v1',
  wishlists: 'goshop.wishlists.v1',
  receipts: 'goshop.receipts.v1',
  guestId: 'goshop.guestId.v1',
  name: 'goshop.name.v1',
  checkout: 'goshop.checkout.v1',
};

const GOSHOP_MAX_QTY = 999;
const GOSHOP_CHECKOUT_KEY_MS = 15 * 60 * 1000;

// ---------- storage helpers ----------

function readLocal(key, fallback) {
  try {
    const raw = localStorage.getItem(key);
    if (!raw) return fallback;
    const value = JSON.parse(raw);
    return value === null || value === undefined ? fallback : value;
  } catch (err) {
    console.warn('go-shop: ignoring bad local data for', key, err);
    return fallback;
  }
}

function writeLocal(key, value) {
  localStorage.setItem(key, JSON.stringify(value));
}

function newID() {
  if (window.crypto && typeof window.crypto.randomUUID === 'function') {
    return window.crypto.randomUUID();
  }
  return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, (c) => {
    const r = (Math.random() * 16) | 0;
    const v = c === 'x' ? r : (r & 0x3) | 0x8;
    return v.toString(16);
  });
}

// guestID is the anonymous author id for reviews. It never leaves this
// browser except as the X-Guest-Id header when submitting a review.
function guestID() {
  let id = localStorage.getItem(GOSHOP_KEYS.guestId);
  if (!id) {
    id = newID();
    localStorage.setItem(GOSHOP_KEYS.guestId, id);
  }
  return id;
}

async function postForm(url, fields) {
  const body = new URLSearchParams();
  Object.entries(fields).forEach(([key, value]) => body.set(key, value));
  return fetch(url, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: body.toString(),
  });
}

// ---------- cart ----------

function readCart() {
  const cart = readLocal(GOSHOP_KEYS.cart, []);
  if (!Array.isArray(cart)) return [];
  return cart.filter((line) => line && typeof line.item_id === 'string' && line.quantity > 0);
}

function writeCart(cart) {
  writeLocal(GOSHOP_KEYS.cart, cart);
  // A changed cart is a new order.
  localStorage.removeItem(GOSHOP_KEYS.checkout);
}

function findCartLine(cart, itemID) {
  return cart.find((line) => line.item_id === itemID);
}

function addToCart(itemID, quantity = 1) {
  const cart = readCart();
  const line = findCartLine(cart, itemID);
  if (line) {
    line.quantity = Math.min(line.quantity + quantity, GOSHOP_MAX_QTY);
  } else {
    cart.push({ item_id: itemID, quantity: Math.min(quantity, GOSHOP_MAX_QTY) });
  }
  writeCart(cart);
  showToast('Added to cart', 'success');
}

function setCartQuantity(itemID, quantity) {
  let cart = readCart();
  if (quantity <= 0) {
    cart = cart.filter((line) => line.item_id !== itemID);
  } else {
    const line = findCartLine(cart, itemID);
    if (line) line.quantity = Math.min(quantity, GOSHOP_MAX_QTY);
  }
  writeCart(cart);
  renderCart();
}

function changeCartQuantity(itemID, delta) {
  const line = findCartLine(readCart(), itemID);
  if (!line) return;
  setCartQuantity(itemID, line.quantity + delta);
}

function removeFromCart(itemID) {
  writeCart(readCart().filter((line) => line.item_id !== itemID));
  renderCart();
}

function clearCart() {
  writeCart([]);
  renderCart();
}

async function renderCart() {
  const container = document.getElementById('cart-content');
  if (!container) return;

  let html;
  try {
    const res = await postForm('/partials/cart/render', { state: JSON.stringify(readCart()) });
    if (!res.ok) throw new Error('cart render failed');
    const found = res.headers.get('X-Cart-Item-Ids');
    if (found !== null) {
      // Drop lines whose items no longer exist in the catalog.
      const ids = found.split(',').filter(Boolean);
      const current = readCart();
      const pruned = current.filter((line) => ids.includes(line.item_id));
      if (pruned.length !== current.length) writeCart(pruned);
    }
    html = await res.text();
  } catch (err) {
    console.error(err);
    container.innerHTML = '<p class="text-muted">Could not load your cart.</p>';
    return;
  }
  container.innerHTML = html;
}

// checkoutKey identifies one checkout. Retrying an unchanged cart soon after a
// lost response (or from another tab) sends the same key, and the server then
// returns the order it already stored instead of creating a second one.
function checkoutKey() {
  const saved = readLocal(GOSHOP_KEYS.checkout, null);
  const age = saved ? Date.now() - saved.at : -1;
  if (saved && typeof saved.key === 'string' && age >= 0 && age < GOSHOP_CHECKOUT_KEY_MS) {
    return saved.key;
  }
  const key = newID();
  writeLocal(GOSHOP_KEYS.checkout, { key, at: Date.now() });
  return key;
}

let checkoutBusy = false;

async function checkoutCart() {
  if (checkoutBusy) return;
  checkoutBusy = true;
  try {
    await placeOrder();
  } finally {
    checkoutBusy = false;
  }
}

async function checkoutErrorMessage(res) {
  try {
    const body = await res.json();
    if (body && typeof body.error === 'string') return body.error;
  } catch (err) {
    // Not JSON: the rate limiter answers in plain text.
  }
  if (res.status === 429) return 'Too many tries. Wait a minute and try again.';
  return 'Could not place the order';
}

async function placeOrder() {
  const cart = readCart();
  if (cart.length === 0) {
    showToast('Your cart is empty', 'error');
    return;
  }
  if (!confirm('Place this order?')) return;

  let receipt;
  try {
    const res = await postForm('/partials/cart/checkout', {
      state: JSON.stringify(cart),
      checkout_key: checkoutKey(),
    });
    if (!res.ok) {
      showToast(await checkoutErrorMessage(res), 'error');
      return;
    }
    receipt = await res.json();
  } catch (err) {
    console.error(err);
    showToast('Could not place the order', 'error');
    return;
  }

  const receipts = readReceipts().filter((entry) => entry.id !== receipt.id);
  receipts.unshift(receipt);
  writeReceipts(receipts);
  writeCart([]);
  window.location.href = '/account/receipts/' + receipt.id;
}

// ---------- wishlists ----------

function readWishlists() {
  const lists = readLocal(GOSHOP_KEYS.wishlists, []);
  if (!Array.isArray(lists)) return [];
  return lists.filter((list) => list && typeof list.id === 'string' && typeof list.name === 'string');
}

function writeWishlists(lists) {
  writeLocal(GOSHOP_KEYS.wishlists, lists);
}

function wishlistSummaries(lists) {
  return lists.map((list) => ({
    id: list.id,
    name: list.name,
    item_count: Array.isArray(list.items) ? list.items.length : 0,
  }));
}

function validWishlistName(name) {
  const clean = (name || '').trim();
  if (clean.length < 1 || clean.length > 100) return null;
  return clean;
}

async function renderWishlistsPage() {
  const container = document.getElementById('wishlists-content');
  if (!container) return;

  try {
    const res = await postForm('/partials/wishlists/render', {
      lists: JSON.stringify(wishlistSummaries(readWishlists())),
    });
    if (!res.ok) throw new Error('wishlists render failed');
    container.innerHTML = await res.text();
  } catch (err) {
    console.error(err);
    container.innerHTML = '<p class="text-muted">Could not load your wishlists.</p>';
  }
}

async function renderWishlistPage(id) {
  const container = document.getElementById('wishlist-content');
  if (!container) return;

  const list = readWishlists().find((entry) => entry.id === id);
  if (!list) {
    container.innerHTML = '<p class="text-muted">This wishlist is not stored in this browser.</p>';
    return;
  }

  try {
    const res = await postForm('/partials/wishlists/detail', { list: JSON.stringify(list) });
    if (!res.ok) throw new Error('wishlist render failed');
    container.innerHTML = await res.text();
  } catch (err) {
    console.error(err);
    container.innerHTML = '<p class="text-muted">Could not load this wishlist.</p>';
  }
}

async function openWishlistPicker(itemID) {
  const container = document.getElementById('item-wishlist');
  if (!container) return;

  try {
    const res = await postForm('/partials/wishlists/picker', {
      item_id: itemID,
      lists: JSON.stringify(wishlistSummaries(readWishlists())),
    });
    if (!res.ok) throw new Error('picker render failed');
    container.innerHTML = await res.text();
  } catch (err) {
    console.error(err);
    showToast('Could not load your wishlists', 'error');
  }
}

async function closeWishlistPicker(itemID) {
  const container = document.getElementById('item-wishlist');
  if (!container) return;

  try {
    const res = await postForm('/partials/wishlists/picker', { item_id: itemID, cancel: '1' });
    container.innerHTML = await res.text();
  } catch (err) {
    console.error(err);
  }
}

async function createWishlist(name) {
  const clean = validWishlistName(name);
  if (!clean) {
    showToast('Name must be 1–100 characters', 'error');
    return;
  }

  const picker = document.querySelector('[data-picker-item]');
  const itemID = picker ? picker.dataset.pickerItem : '';
  const list = {
    id: newID(),
    name: clean,
    items: itemID ? [itemID] : [],
    created_at: new Date().toISOString(),
  };

  const lists = readWishlists();
  lists.push(list);
  writeWishlists(lists);

  if (itemID) {
    showToast('Added to ' + clean, 'success');
    await openWishlistPicker(itemID);
    return;
  }
  window.location.href = '/account/wishlists/' + list.id;
}

async function renameWishlist(id, name) {
  const clean = validWishlistName(name);
  if (!clean) {
    showToast('Name must be 1–100 characters', 'error');
    return;
  }

  const lists = readWishlists();
  const list = lists.find((entry) => entry.id === id);
  if (!list) return;

  list.name = clean;
  writeWishlists(lists);
  showToast('List renamed', 'success');
  await renderWishlistPage(id);
}

function deleteWishlist(id) {
  if (!confirm('Delete this list?')) return;
  writeWishlists(readWishlists().filter((list) => list.id !== id));
  window.location.href = '/account/wishlists';
}

async function addToWishlist(wishlistID, itemID) {
  const lists = readWishlists();
  const list = lists.find((entry) => entry.id === wishlistID);
  if (!list) return;

  list.items = Array.isArray(list.items) ? list.items : [];
  if (!list.items.includes(itemID)) list.items.push(itemID);
  writeWishlists(lists);

  showToast('Added to ' + list.name, 'success');
  await openWishlistPicker(itemID);
}

async function removeFromWishlist(wishlistID, itemID) {
  const lists = readWishlists();
  const list = lists.find((entry) => entry.id === wishlistID);
  if (!list) return;

  list.items = (Array.isArray(list.items) ? list.items : []).filter((id) => id !== itemID);
  writeWishlists(lists);
  await renderWishlistPage(wishlistID);
}

// ---------- receipts ----------

function readReceipts() {
  const receipts = readLocal(GOSHOP_KEYS.receipts, []);
  if (!Array.isArray(receipts)) return [];
  return receipts.filter((receipt) => receipt && typeof receipt.id === 'string');
}

function writeReceipts(receipts) {
  writeLocal(GOSHOP_KEYS.receipts, receipts);
}

async function renderReceiptsPage() {
  const container = document.getElementById('receipts-content');
  if (!container) return;

  try {
    const res = await postForm('/partials/receipts/render', {
      receipts: JSON.stringify(readReceipts()),
    });
    if (!res.ok) throw new Error('receipts render failed');
    container.innerHTML = await res.text();
  } catch (err) {
    console.error(err);
    container.innerHTML = '<p class="text-muted">Could not load your receipts.</p>';
  }
}

async function renderReceiptPage(id) {
  const container = document.getElementById('receipt-content');
  if (!container) return;

  const receipt = readReceipts().find((entry) => entry.id === id);
  if (!receipt) {
    container.innerHTML = '<p class="text-muted">This receipt is not stored in this browser.</p>';
    return;
  }

  try {
    const res = await postForm('/partials/receipts/detail', { receipt: JSON.stringify(receipt) });
    if (!res.ok) throw new Error('receipt render failed');
    container.innerHTML = await res.text();
    if (window.htmx && typeof window.htmx.process === 'function') {
      window.htmx.process(container);
    }
  } catch (err) {
    console.error(err);
    container.innerHTML = '<p class="text-muted">Could not load this receipt.</p>';
  }
}

function buyAgain(receiptID) {
  const receipt = readReceipts().find((entry) => entry.id === receiptID);
  if (!receipt) return;

  const cart = readCart();
  (receipt.lines || []).forEach((line) => {
    if (!line || typeof line.item_id !== 'string' || line.quantity < 1) return;
    const existing = findCartLine(cart, line.item_id);
    if (existing) {
      existing.quantity = Math.min(existing.quantity + line.quantity, GOSHOP_MAX_QTY);
    } else {
      cart.push({ item_id: line.item_id, quantity: Math.min(line.quantity, GOSHOP_MAX_QTY) });
    }
  });
  writeCart(cart);
  window.location.href = '/cart';
}

// ---------- hydration ----------

function hydrate(root) {
  const scope = root && typeof root.querySelectorAll === 'function' ? root : document;

  const pages = [];
  if (scope.matches && scope.matches('[data-hydrate]')) pages.push(scope);
  scope.querySelectorAll('[data-hydrate]').forEach((element) => pages.push(element));

  pages.forEach((element) => {
    switch (element.dataset.hydrate) {
      case 'cart':
        renderCart();
        break;
      case 'wishlists':
        renderWishlistsPage();
        break;
      case 'wishlist':
        renderWishlistPage(element.dataset.wishlistId);
        break;
      case 'receipts':
        renderReceiptsPage();
        break;
      case 'receipt':
        renderReceiptPage(element.dataset.receiptId);
        break;
    }
  });

  // The reviews section is lazy-loaded, so pick up the saved display name
  // whenever it (or any page) swaps in.
  scope.querySelectorAll('.review-form input[name="name"]').forEach((input) => {
    if (!input.value) {
      const saved = localStorage.getItem(GOSHOP_KEYS.name);
      if (saved) input.value = saved;
    }
  });
}

function clearLocalData() {
  if (!confirm('Erase your cart, wishlists, receipts and name from this browser?')) return;
  Object.values(GOSHOP_KEYS).forEach((key) => localStorage.removeItem(key));
  showToast('Local data cleared', 'success');
  window.location.href = '/account';
}

// ---------- events ----------

document.addEventListener('click', (event) => {
  const target = event.target;
  if (!target || typeof target.closest !== 'function') return;

  const addButton = target.closest('[data-add-to-cart]');
  if (addButton) {
    addToCart(addButton.dataset.addToCart);
    return;
  }

  const increment = target.closest('[data-cart-inc]');
  if (increment) {
    changeCartQuantity(increment.dataset.cartInc, 1);
    return;
  }

  const decrement = target.closest('[data-cart-dec]');
  if (decrement) {
    changeCartQuantity(decrement.dataset.cartDec, -1);
    return;
  }

  const removeButton = target.closest('[data-cart-remove]');
  if (removeButton) {
    removeFromCart(removeButton.dataset.cartRemove);
    return;
  }

  const clearButton = target.closest('[data-cart-clear]');
  if (clearButton) {
    if (confirm('Clear your entire cart?')) clearCart();
    return;
  }

  const checkoutButton = target.closest('[data-cart-checkout]');
  if (checkoutButton) {
    checkoutCart();
    return;
  }

  const wishlistOpen = target.closest('[data-wishlist-open]');
  if (wishlistOpen) {
    openWishlistPicker(wishlistOpen.dataset.wishlistOpen);
    return;
  }

  const wishlistAdd = target.closest('[data-wishlist-add]');
  if (wishlistAdd) {
    const picker = wishlistAdd.closest('[data-picker-item]');
    if (picker) addToWishlist(wishlistAdd.dataset.wishlistAdd, picker.dataset.pickerItem);
    return;
  }

  const wishlistCancel = target.closest('[data-wishlist-cancel]');
  if (wishlistCancel) {
    const picker = wishlistCancel.closest('[data-picker-item]');
    if (picker) closeWishlistPicker(picker.dataset.pickerItem);
    return;
  }

  const wishlistRemove = target.closest('[data-wishlist-remove]');
  if (wishlistRemove) {
    removeFromWishlist(wishlistRemove.dataset.wishlistRemove, wishlistRemove.dataset.itemId);
    return;
  }

  const wishlistDelete = target.closest('[data-wishlist-delete]');
  if (wishlistDelete) {
    deleteWishlist(wishlistDelete.dataset.wishlistDelete);
    return;
  }

  const buyAgainButton = target.closest('[data-receipt-buy-again]');
  if (buyAgainButton) {
    buyAgain(buyAgainButton.dataset.receiptBuyAgain);
    return;
  }

  const clearLocal = target.closest('[data-local-clear]');
  if (clearLocal) {
    clearLocalData();
  }
});

document.addEventListener('submit', (event) => {
  const form = event.target;
  if (!form || !form.matches) return;

  if (form.matches('[data-wishlist-create]') || form.matches('[data-wishlist-create-from-picker]')) {
    event.preventDefault();
    const input = form.querySelector('input[name="name"]');
    createWishlist(input ? input.value : '');
    return;
  }

  if (form.matches('[data-wishlist-rename]')) {
    event.preventDefault();
    const input = form.querySelector('input[name="name"]');
    renameWishlist(form.dataset.wishlistRename, input ? input.value : '');
  }
});

// Every HTMX request carries the browser-local guest id so the reviews
// partial can tell which review belongs to this browser.
document.body.addEventListener('htmx:configRequest', (event) => {
  event.detail.headers['X-Guest-Id'] = guestID();
});

document.body.addEventListener('htmx:beforeRequest', (event) => {
  const form = event.detail.elt;
  if (!form || !form.matches || !form.matches('.review-form')) return;
  const input = form.querySelector('input[name="name"]');
  if (input && input.value.trim()) {
    localStorage.setItem(GOSHOP_KEYS.name, input.value.trim());
  }
});

document.body.addEventListener('htmx:afterSwap', (event) => hydrate(event.detail.target));

document.addEventListener('DOMContentLoaded', () => hydrate(document));
