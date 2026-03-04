// Map Editor JavaScript
let currentTool = 'select';
let isDrawing = false;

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

  applyTool(cell);
  updateMapData();
  updateStats();
}

function applyTool(cell) {
  switch (currentTool) {
    case 'aisle':
      cell.className = 'editor-cell aisle';
      cell.dataset.type = 'aisle';
      cell.innerHTML = '<span>A</span>';
      break;
    case 'wall':
      cell.className = 'editor-cell wall';
      cell.dataset.type = 'wall';
      cell.innerHTML = '<span>W</span>';
      break;
    case 'erase':
      cell.className = 'editor-cell floor';
      cell.dataset.type = 'floor';
      cell.innerHTML = '';
      break;
  }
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
      cell.onclick = () => handleCellClick(cell);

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
  const width = parseInt(getComputedStyle(grid).getPropertyValue('--cols'));
  const height = parseInt(getComputedStyle(grid).getPropertyValue('--rows'));

  const aisles = [];
  const walls = [];

  grid.querySelectorAll('.editor-cell').forEach(cell => {
    const x = parseInt(cell.dataset.x);
    const y = parseInt(cell.dataset.y);
    const type = cell.dataset.type;

    if (type === 'aisle') {
      aisles.push({ x, y });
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

// Enable drag-to-draw
document.addEventListener('mousedown', (e) => {
  if (e.target.classList.contains('editor-cell') && currentTool !== 'select') {
    isDrawing = true;
    handleCellClick(e.target);
  }
});

document.addEventListener('mousemove', (e) => {
  if (isDrawing && e.target.classList.contains('editor-cell')) {
    handleCellClick(e.target);
  }
});

document.addEventListener('mouseup', () => {
  isDrawing = false;
});

// Touch support
document.addEventListener('touchstart', (e) => {
  if (e.target.classList.contains('editor-cell') && currentTool !== 'select') {
    isDrawing = true;
    handleCellClick(e.target);
  }
});

document.addEventListener('touchmove', (e) => {
  if (isDrawing) {
    const touch = e.touches[0];
    const element = document.elementFromPoint(touch.clientX, touch.clientY);
    if (element && element.classList.contains('editor-cell')) {
      handleCellClick(element);
    }
  }
});

document.addEventListener('touchend', () => {
  isDrawing = false;
});

// Initialize on page load
document.addEventListener('DOMContentLoaded', () => {
  updateMapData();
  updateStats();
});
