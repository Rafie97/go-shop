# 02 — Responsive CSS foundation

## Goal

Make the customer app and the admin portal look right from a small phone
(320px wide) up to a laptop (1440px), with spacing and text that scale
smoothly instead of jumping. Later plans use the variables added here.

## Decisions (already made, don't change them)

- **The customer app uses extra width on bigger screens.** It stays a
  single column on phones, gets more columns on tablets and laptops, and
  caps at `--content-max` so lines don't get too long.
- **The tab bar stays at the bottom on every screen size**, but its contents
  are centred and capped at the same width as the page.
- **The admin sidebar becomes a horizontal, scrollable top nav under
  768px.** Right now it's hidden there, with nothing to replace it.
- **Breakpoints:** `40rem` (640px) and `64rem` (1024px). Use `min-width`
  media queries (mobile first) in `app.css`.

## Known bugs this plan fixes

1. **The customer map grid collapses into one column.** `.map-grid` uses
   `repeat(var(--cols), 1fr)`, but nothing sets `--cols` or `--rows`. The
   templates only write `data-cols` and `data-rows` attributes.
2. **The admin portal has no navigation under 768px**, because
   `admin.css` sets `.sidebar { display: none; }`.
3. **Admin can't edit items or recipes under 1024px**, because
   `admin.css` sets `.edit-panel, .recipe-panel { display: none; }`.
4. **`templates/pages/connect.templ` has a `<style>` block.** Move it into
   `app.css`.

## Steps

### 1. Add size variables to `:root` in `static/css/app.css`

Add these to the existing `:root` block. Keep the existing colour variables.

```css
  /* Spacing: scales between phone and laptop widths */
  --space-1: clamp(0.25rem, 0.2rem + 0.25vw, 0.375rem);
  --space-2: clamp(0.5rem, 0.4rem + 0.5vw, 0.75rem);
  --space-3: clamp(0.75rem, 0.6rem + 0.75vw, 1.125rem);
  --space-4: clamp(1rem, 0.8rem + 1vw, 1.5rem);
  --space-5: clamp(1.5rem, 1.2rem + 1.5vw, 2.25rem);
  --space-6: clamp(2rem, 1.6rem + 2vw, 3rem);

  /* Type scale */
  --text-xs: clamp(0.7rem, 0.68rem + 0.1vw, 0.75rem);
  --text-sm: clamp(0.8rem, 0.78rem + 0.15vw, 0.875rem);
  --text-base: clamp(0.95rem, 0.92rem + 0.2vw, 1rem);
  --text-lg: clamp(1.1rem, 1.05rem + 0.3vw, 1.25rem);
  --text-xl: clamp(1.3rem, 1.2rem + 0.5vw, 1.5rem);
  --text-2xl: clamp(1.6rem, 1.4rem + 1vw, 2rem);

  /* Layout */
  --content-max: 72rem;
  --card-min: 10rem;
  --touch-target: 2.75rem;
```

Copy the same spacing and type variables into the `:root` of `admin.css` if
it has its own `:root`. If `admin.css` relies on `app.css` being loaded
too, check the admin layout in `templates/layouts/admin.templ` and add
the variables wherever they will be available on admin pages.

### 2. Page width

In `app.css`, change `.page`:

```css
.page {
  padding: var(--space-4);
  max-width: var(--content-max);
  margin: 0 auto;
}
```

Change `.tab-bar` so its items are centred and capped. Keep it fixed to the
bottom:

```css
.tab-bar {
  /* keep the existing properties, plus: */
  padding-inline: max(var(--space-2), calc((100vw - var(--content-max)) / 2));
}
```

### 3. Replace fixed sizes

Go through `app.css` section by section. For **layout** values (padding,
margin, gap, font-size, widths of containers and images):

- `padding`, `margin` and `gap` in rem: use the nearest `--space-*`.
- `font-size` in rem: use the nearest `--text-*`.
- Fixed `width` or `height` in px on containers and images: remove them.
  Use `max-width: 100%`, `aspect-ratio`, or `min()` instead. For example,
  a 120px image box becomes `width: min(7.5rem, 30vw); aspect-ratio: 1;`.
- Buttons and other tappable elements: `min-height: var(--touch-target)`.

Keep pixel sizes for icons (`.tab-icon`, SVG icons), borders and shadows.
Those should not scale.

### 4. Grids that adapt

Change grids of cards to fill the available width:

```css
.promo-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(var(--card-min), 100%), 1fr));
  gap: var(--space-3);
}
```

Apply the same pattern to any other card grid in `app.css`.

### 5. Wide-screen layouts (`min-width: 64rem`)

Add one section at the end of `app.css`:

```css
/* Wide screens */
@media (min-width: 64rem) {
  .cart-content {
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(18rem, 1fr);
    gap: var(--space-5);
    align-items: start;
  }
  .cart-summary {
    position: sticky;
    top: var(--space-4);
  }
  .scan-page {
    display: grid;
    grid-template-columns: minmax(0, 3fr) minmax(18rem, 2fr);
    gap: var(--space-5);
    align-items: start;
  }
}
```

Check the cart markup in `templates/pages/cart.templ`: `.cart-items` and
`.cart-summary` must be the two direct children of `.cart-content` for the
grid to work. If they aren't, wrap them so they are, without changing any
`id` that HTMX targets.

### 6. Fix the map grid

In `static/js/app.js`, add a function that copies the data attributes into
CSS variables, and run it on page load and after every HTMX swap:

```js
function applyGridVars(root = document) {
  root.querySelectorAll('[data-cols][data-rows]').forEach((el) => {
    el.style.setProperty('--cols', el.dataset.cols);
    el.style.setProperty('--rows', el.dataset.rows);
  });
}
document.addEventListener('DOMContentLoaded', () => applyGridVars());
document.body.addEventListener('htmx:afterSwap', (e) => applyGridVars(e.target));
```

`app.js` may already have a `DOMContentLoaded` listener or an
`htmx:afterSwap` listener. If so, call `applyGridVars` from the existing
one instead of adding a second. Check `templates/admin/mapeditor.templ` and
`static/js/map-editor.js`: if the admin map relies on the same variables,
make sure `app.js` is loaded on that page, or call the same code from
`map-editor.js`.

Also cap the map so it isn't enormous on a laptop:

```css
.map-grid {
  width: min(100%, 48rem);
  margin-inline: auto;
}
```

### 7. Admin portal

In `static/css/admin.css`:

- Replace the `max-width: 768px` rule that hides `.sidebar`. Under 768px,
  the sidebar should become a horizontal bar at the top: links in a row,
  scrollable sideways (`overflow-x: auto`), with no fixed width.
  `.admin-main` then takes the full width below it. Read
  `templates/components/sidebar.templ` to see the markup before writing the
  rules; hide only the parts that don't fit in a row, like the user info
  block, and never hide the links.
- Replace the `max-width: 1024px` rule that hides `.edit-panel` and
  `.recipe-panel`. Under 1024px, the panels should stack **below** the
  list (single column), not disappear.
- Change the sidebar's fixed `width: 240px` to
  `width: clamp(12rem, 18vw, 15rem)`.

### 8. Move the Connect page styles

Move everything inside the `<style>` block in
`templates/pages/connect.templ` into a `/* Connect page */` section in
`app.css`, then delete the `<style>` block. Replace the fixed
`width: 256px; height: 256px` on `.qr-code` with
`width: min(16rem, 70vw); height: auto; aspect-ratio: 1;`.

## Verify

1. Run the commands in the README's Verify section.
2. Run the app and open browser devtools in responsive mode. Check each
   page (`/scan`, `/promo`, `/map`, `/cart`, `/account`, `/connect`,
   `/admin`, `/admin/inventory`, `/admin/recipes`, `/admin/map`) at
   **320px, 768px and 1280px** wide.
3. At every width:
   - There is no sideways scrolling of the whole page.
   - Text never overflows its box.
   - Buttons are at least 44px tall.
4. On `/map`, the grid shows the correct number of columns, with square
   cells.
5. On `/promo` at 1280px, there are more than two columns.
6. On `/cart` at 1280px with items in the cart, the summary sits to the
   right of the list.
7. At 375px wide, the admin portal has visible navigation links, and
   clicking an item in `/admin/inventory` shows its edit form.
