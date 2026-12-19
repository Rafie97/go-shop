// Map Editor JavaScript
let currentTool = 'select';
let isDrawing = false;
let aisleProducts = {}; // "x,y" -> [itemID, ...]; saved together with the map
let catalog = [];       // [{id, name}] from data-catalog
let selectedCell = null;

function setTool(tool) {
  currentTool = tool;

  // Update button states
  document.querySelectorAll('.tool-btn').forEach(btn => {
    btn.classList.toggle('active', btn.dataset.tool === tool);
  });
}

function handleCellClick(cell) {
  if (currentTool === 'select') {
    // Select mode - show info about cell
    const x = cell.dataset.x;
    const y = cell.dataset.y;
    console.log(`Selected cell (${x}, ${y}): ${cell.dataset.type}`);
    return;
  }

  const before = cell.dataset.type;
  applyTool(cell);
  if (cell.dataset.type !== before) {
    updateMapData();
    updateStats();
  }

  // If the aisle being edited stops being an aisle, close its panel.
  if (selectedCell === cell && cell.dataset.type !== 'aisle') {
    closeAislePanel();
  }
}

function applyTool(cell) {
  let type = null;
  let label = '';

  switch (currentTool) {
    case 'aisle':
      type = 'aisle';
      label = 'A';
      break;
    case 'wall':
      type = 'wall';
      label = 'W';
      break;
    case 'erase':
      type = 'floor';
      break;
    default:
      return;
  }

  // Painting a cell that already has this type is a no-op. This keeps dragging
  // cheap and avoids rewriting the cell's DOM while the mouse moves over it.
  if (cell.dataset.type === type) {
    return;
  }

  cell.className = 'editor-cell ' + type;
  cell.dataset.type = type;
  cell.innerHTML = label ? `<span>${label}</span>` : '';
}

function resizeGrid() {
  const width = parseInt(document.getElementById('map-width').value);
  const height = parseInt(document.getElementById('map-height').value);

  if (width < 5 || width > 50 || height < 5 || height > 50) {
    alert('Grid size must be between 5 and 50');
    return;
  }

  const grid = document.getElementById('map-editor-grid');
  grid.style.setProperty('--cols', width);
  grid.style.setProperty('--rows', height);
  grid.dataset.cols = width;
  grid.dataset.rows = height;

  closeAislePanel();

  // Drop assignments that fall outside the new grid.
  Object.keys(aisleProducts).forEach(key => {
    const [x, y] = key.split(',').map(Number);
    if (x >= width || y >= height) {
      delete aisleProducts[key];
    }
  });

  // Get current cells data
  const currentCells = {};
  grid.querySelectorAll('.editor-cell').forEach(cell => {
    const key = `${cell.dataset.x},${cell.dataset.y}`;
    currentCells[key] = cell.dataset.type;
  });

  // Rebuild grid
  grid.innerHTML = '';
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const cell = document.createElement('div');
      cell.className = 'editor-cell';
      cell.dataset.x = x;
      cell.dataset.y = y;

      // Restore previous cell state if it exists
      const key = `${x},${y}`;
      const type = currentCells[key] || 'floor';
      cell.dataset.type = type;
      cell.classList.add(type);

      if (type === 'aisle') {
        cell.innerHTML = '<span>A</span>';
      } else if (type === 'wall') {
        cell.innerHTML = '<span>W</span>';
      }

      grid.appendChild(cell);
    }
  }

  updateMapData();
  updateStats();
}

function updateMapData() {
  const grid = document.getElementById('map-editor-grid');
  // Read the dimensions from the data attributes: they are server-rendered
  // and kept in sync by resizeGrid. The CSS variables are applied later by
  // app.js, so they can still be empty during the first DOMContentLoaded.
  const width = parseInt(grid.dataset.cols, 10);
  const height = parseInt(grid.dataset.rows, 10);
  if (!width || !height) {
    return;
  }

  const aisles = [];
  const walls = [];

  grid.querySelectorAll('.editor-cell').forEach(cell => {
    const x = parseInt(cell.dataset.x);
    const y = parseInt(cell.dataset.y);
    const type = cell.dataset.type;

    if (type === 'aisle') {
      aisles.push({ x, y, item_ids: aisleProducts[`${x},${y}`] || [] });
    } else if (type === 'wall') {
      walls.push({ x, y });
    }
  });

  const mapData = {
    width,
    height,
    aisles,
    walls
  };

  document.getElementById('map-data').value = JSON.stringify(mapData);
}

function updateStats() {
  const grid = document.getElementById('map-editor-grid');

  let aisleCount = 0;
  let wallCount = 0;

  grid.querySelectorAll('.editor-cell').forEach(cell => {
    if (cell.dataset.type === 'aisle') aisleCount++;
    if (cell.dataset.type === 'wall') wallCount++;
  });

  const aisleEl = document.getElementById('aisle-count');
  const wallEl = document.getElementById('wall-count');

  if (aisleEl) aisleEl.textContent = aisleCount;
  if (wallEl) wallEl.textContent = wallCount;
}

// ---------- aisle item assignment ----------

function aisleKey(cell) {
  return `${cell.dataset.x},${cell.dataset.y}`;
}

// handleCellSelect runs on click (not drag) after the tool has been applied:
// clicking an aisle opens the item panel for it.
function handleCellSelect(cell) {
  if (currentTool === 'select') {
    if (cell.dataset.type === 'aisle') {
      selectAisle(cell);
    } else {
      closeAislePanel();
    }
    return;
  }

  if (currentTool === 'aisle' && cell.dataset.type === 'aisle') {
    selectAisle(cell);
  }
}

function selectAisle(cell) {
  if (selectedCell && selectedCell !== cell) {
    selectedCell.classList.remove('selected');
    const search = document.getElementById('aisle-item-search');
    if (search) search.value = '';
  }
  selectedCell = cell;
  cell.classList.add('selected');
  renderAislePanel();
}

function closeAislePanel() {
  if (selectedCell) {
    selectedCell.classList.remove('selected');
    selectedCell = null;
  }
  const panel = document.getElementById('aisle-panel');
  if (panel) panel.hidden = true;
}

function renderAislePanel() {
  const panel = document.getElementById('aisle-panel');
  if (!panel || !selectedCell) return;

  const key = aisleKey(selectedCell);
  const assigned = aisleProducts[key] || [];

  const title = document.getElementById('aisle-panel-title');
  if (title) {
    title.textContent = `Aisle (${selectedCell.dataset.x}, ${selectedCell.dataset.y})`;
  }

  const searchInput = document.getElementById('aisle-item-search');
  const query = searchInput ? searchInput.value.trim().toLowerCase() : '';

  const list = document.getElementById('aisle-panel-items');
  if (list) {
    list.innerHTML = '';

    const matches = catalog.filter((item) => !query || item.name.toLowerCase().includes(query));
    if (matches.length === 0) {
      const empty = document.createElement('li');
      empty.className = 'aisle-panel-empty';
      empty.textContent = catalog.length === 0 ? 'No items in the catalog yet.' : 'No items match your search.';
      list.appendChild(empty);
    }

    matches.forEach((item) => {
      const isAssigned = assigned.includes(item.id);

      const li = document.createElement('li');
      li.className = 'aisle-panel-item' + (isAssigned ? ' assigned' : '');

      const name = document.createElement('span');
      name.className = 'aisle-panel-item-name';
      name.textContent = item.name;
      li.appendChild(name);

      const toggle = document.createElement('button');
      toggle.type = 'button';
      toggle.className = isAssigned ? 'btn btn-ghost btn-sm' : 'btn btn-primary btn-sm';
      toggle.textContent = isAssigned ? 'Remove' : 'Add';
      toggle.onclick = () => {
        if (isAssigned) {
          removeItemFromAisle(key, item.id);
        } else {
          addItemToAisle(key, item.id);
        }
      };
      li.appendChild(toggle);

      list.appendChild(li);
    });
  }

  panel.hidden = false;
}

function addItemToAisle(key, itemID) {
  if (!itemID) return;
  const items = aisleProducts[key] || (aisleProducts[key] = []);
  if (!items.includes(itemID)) {
    items.push(itemID);
  }
  updateMapData();
  renderAislePanel();
}

function removeItemFromAisle(key, itemID) {
  aisleProducts[key] = (aisleProducts[key] || []).filter((id) => id !== itemID);
  updateMapData();
  renderAislePanel();
}

// Drag-to-draw: cells are painted only while the primary mouse button (or a
// finger) is held down. The drawing state also resets when the button is
// released outside the window, so it can't get stuck.
function cellFromEvent(event) {
  const target = event.target;
  if (!target || typeof target.closest !== 'function') return null;
  return target.closest('.editor-cell');
}

function inMapCanvas(target) {
  return !!(target && typeof target.closest === 'function' && target.closest('.map-editor-container'));
}

function inMapEditor(target) {
  return !!(target && typeof target.closest === 'function' && target.closest('.map-editor-page'));
}

function clearEditorSelection() {
  if (window.getSelection) {
    const selection = window.getSelection();
    if (selection && selection.rangeCount > 0) {
      selection.removeAllRanges();
    }
  }
}

function stopDrawing() {
  isDrawing = false;
}

document.addEventListener('mousedown', (e) => {
  if (e.button !== 0) return; // primary button only
  const cell = cellFromEvent(e);
  if (!cell) return;

  // A mousedown on the canvas must never start a text selection, whatever the
  // tool is. (Selected text persists after mouseup and the next drag would
  // become a native drag-and-drop, swallowing our mouseup.)
  e.preventDefault();
  clearEditorSelection();

  if (currentTool === 'select') return;

  isDrawing = true;
  handleCellClick(cell);
});

// Belt and braces for selection / native drag inside the map editor.
document.addEventListener('selectstart', (e) => {
  if (inMapCanvas(e.target)) {
    e.preventDefault();
  }
}, true);

document.addEventListener('dragstart', (e) => {
  if (inMapEditor(e.target)) {
    e.preventDefault();
  }
}, true);

document.addEventListener('mousemove', (e) => {
  if (!isDrawing) return;

  // If the button was released somewhere we didn't get a mouseup for
  // (outside the window, over browser chrome, after alt-tab), stop drawing.
  if ((e.buttons & 1) === 0) {
    isDrawing = false;
    return;
  }

  const cell = cellFromEvent(e);
  if (cell) {
    handleCellClick(cell);
  }
});

window.addEventListener('mouseup', stopDrawing);
window.addEventListener('blur', stopDrawing);
document.addEventListener('mouseleave', stopDrawing);
document.addEventListener('visibilitychange', () => {
  if (document.hidden) stopDrawing();
});

// Touch support
document.addEventListener('touchstart', (e) => {
  if (currentTool === 'select') return;
  const cell = cellFromEvent(e);
  if (!cell) return;

  isDrawing = true;
  handleCellClick(cell);
}, { passive: true });

document.addEventListener('touchmove', (e) => {
  if (!isDrawing) return;
  const touch = e.touches[0];
  if (!touch) return;

  const element = document.elementFromPoint(touch.clientX, touch.clientY);
  const cell = element && typeof element.closest === 'function' ? element.closest('.editor-cell') : null;
  if (cell) {
    handleCellClick(cell);
  }
  e.preventDefault(); // keep the page from scrolling while drawing
}, { passive: false });

document.addEventListener('touchend', stopDrawing);
document.addEventListener('touchcancel', stopDrawing);

// Click handling via delegation, so the markup needs no inline event handlers.
document.addEventListener('click', (e) => {
  const target = e.target;
  if (!target || typeof target.closest !== 'function') return;

  const toolBtn = target.closest('.tool-btn');
  if (toolBtn) {
    setTool(toolBtn.dataset.tool);
    return;
  }

  if (target.closest('[data-map-resize]')) {
    resizeGrid();
    return;
  }

  const cell = cellFromEvent(e);
  if (cell) {
    handleCellClick(cell);
    handleCellSelect(cell);
  }
});

// Initialize on page load
document.addEventListener('DOMContentLoaded', () => {
  const page = document.querySelector('.map-editor-page');

  if (page && page.dataset.aisleProducts) {
    try {
      const parsed = JSON.parse(page.dataset.aisleProducts);
      if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
        aisleProducts = parsed;
      }
    } catch (err) {
      console.warn('map-editor: ignoring bad aisle data', err);
    }
  }

  if (page && page.dataset.catalog) {
    try {
      const parsed = JSON.parse(page.dataset.catalog);
      if (Array.isArray(parsed)) {
        catalog = parsed.filter((item) => item && typeof item.id === 'string' && typeof item.name === 'string');
      }
    } catch (err) {
      console.warn('map-editor: ignoring bad catalog data', err);
    }
  }

  const searchInput = document.getElementById('aisle-item-search');
  if (searchInput) {
    searchInput.addEventListener('input', renderAislePanel);
  }

  const closeButton = document.getElementById('aisle-panel-close');
  if (closeButton) {
    closeButton.onclick = closeAislePanel;
  }

  updateMapData();
  updateStats();
});
