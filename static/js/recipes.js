// Recipe editor helpers (loaded by the admin Recipes page).

function addIngredient(id, name, price) {
  const container = document.getElementById('selected-ingredients');
  if (!container) return;
  if (document.getElementById('ingredient-' + id)) return;

  const chip = document.createElement('div');
  chip.className = 'ingredient-chip';
  chip.id = 'ingredient-' + id;

  const hidden = document.createElement('input');
  hidden.type = 'hidden';
  hidden.name = 'ingredients[]';
  hidden.value = id;

  const label = document.createElement('span');
  label.textContent = name;

  const priceEl = document.createElement('span');
  priceEl.className = 'ingredient-price';
  priceEl.textContent = '$' + Number(price).toFixed(2);

  const remove = document.createElement('button');
  remove.type = 'button';
  remove.className = 'chip-remove';
  remove.setAttribute('data-remove-parent', '');
  remove.textContent = '\u00d7';

  chip.appendChild(hidden);
  chip.appendChild(label);
  chip.appendChild(priceEl);
  chip.appendChild(remove);
  container.appendChild(chip);
}

// Enter in the ingredient search box searches (htmx "search" trigger)
// instead of submitting the whole recipe form.
document.addEventListener('keydown', (event) => {
  const target = event.target;
  if (event.key === 'Enter' && target && target.matches && target.matches('[data-recipe-search]')) {
    event.preventDefault();
  }
});

document.addEventListener('click', (event) => {
  const target = event.target;
  if (!target || typeof target.closest !== 'function') return;

  const add = target.closest('[data-add-ingredient-id]');
  if (add) {
    addIngredient(
      add.dataset.addIngredientId,
      add.dataset.addIngredientName,
      parseFloat(add.dataset.addIngredientPrice)
    );
    return;
  }

  const remove = target.closest('[data-remove-parent]');
  if (remove && remove.parentElement) {
    remove.parentElement.remove();
  }
});
