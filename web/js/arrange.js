// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// How the overview is laid out: columns, density, the shape of the groups and
// the order of everything on it. Each browser keeps its own, because a phone
// and a desk screen want different things.
const layoutDefaults = { cols: 0, rows: 0, compact: false, shape: 'rows', order: {}, slots: {} };
let layout = { ...layoutDefaults };
try { layout = { ...layoutDefaults, ...JSON.parse(localStorage.getItem('pfc.layout') || '{}') }; } catch { /* start over */ }
let arranging = false;

// Items in the order chosen; those never moved keep their place at the end.
function arranged(kind, items, key) {
  const order = layout.order[kind] || [];
  const at = x => { const i = order.indexOf(key(x)); return i < 0 ? order.length : i; };
  return [...items].sort((a, b) => at(a) - at(b));
}

// The arrows shown while arranging; dragging does the same with a mouse.
function movers(kind, label) {
  if (!arranging) return '';
  const [back, on] = kind === 'fan' || kind === 'tile' || kind === 'gpu' ? ['◀', '▶'] : ['▲', '▼'];
  return html`<span class="movers"><span class="grip" title="Drag to move">⠿</span><button type="button" data-move="-1" title="Move ${label} back">${back}</button><button type="button" data-move="1" title="Move ${label} forward">${on}</button></span>`;
}
const sortable = (kind, key) => html`data-sort="${kind}" data-id="${key}" ${arranging ? html`draggable="true"` : ''}`;

function applyLayout() {
  localStorage.setItem('pfc.layout', JSON.stringify(layout));
  const tab = $('tab-overview');
  tab.classList.toggle('compact', layout.compact);
  tab.classList.toggle('arranging', arranging);
  tab.classList.toggle('fixedCols', layout.cols > 0);
  tab.dataset.shape = layout.shape;
  tab.style.setProperty('--cols', layout.cols || 1);
  document.querySelector('main').classList.toggle('wide', layout.cols > 2); // counts while the overview shows
  $('layoutBar').hidden = !arranging;
  $('layoutBtn').classList.toggle('active', arranging);
  $('layoutBtn').textContent = arranging ? '✓ Done' : '▦ Edit Layout';
  document.querySelectorAll('#layoutRows button').forEach(b => { b.classList.toggle('active', +b.dataset.rows === layout.rows); b.disabled = !layout.cols; });
  $('layoutHint').textContent = !layout.cols ? 'Choose a number of columns to get a grid with places to drop the cards.'
    : layout.shape === 'columns' ? 'Side by side, each group is a column: drag the groups, or the fans within one.'
      : 'Drag a card to any place of the grid, or onto another to swap them.';
  document.querySelectorAll('#layoutCols button').forEach(b => b.classList.toggle('active', +b.dataset.cols === layout.cols));
  document.querySelectorAll('#layoutShape button').forEach(b => b.classList.toggle('active', b.dataset.shape === layout.shape));
  $('layoutCompact').checked = layout.compact;
  for (const el of $('sections').children) {
    el.style.order = (layout.order.section || ['temps', 'fans', 'gpus']).indexOf(el.dataset.id);
    el.draggable = arranging;
    el.querySelector(':scope > .sectionBar').hidden = !arranging || el.dataset.id === 'gpus' && !(status && gpuList().length && !(layout.shape === 'flat' && cfg.fans.length));
  }
}

function redrawOverview() {
  applyLayout();
  gpuKeys = '';
  renderOverview();
  updateLive();
}

// With a number of columns chosen, every card has a place of its own in a grid,
// and places may be left empty. A screen too narrow for that grid just flows.
function placeCards() {
  for (const grid of document.querySelectorAll('#tab-overview .cardGrid, #gpus, #tab-overview .curveGrid')) {
    const items = [...grid.children].filter(x => x.dataset.sort && !x.hidden);
    const sideBySide = layout.shape === 'columns' && grid.closest('.groupBlock');
    const board = layout.cols > 0 && items.length && grid.offsetParent && !sideBySide && getComputedStyle(grid).gridTemplateColumns.split(' ').length === layout.cols;
    const free = [];
    if (board) {
      const cells = new Map(), used = new Set();
      for (const item of items) {
        const saved = layout.slots[slotKey(item)];
        if (saved !== undefined && !used.has(saved)) { cells.set(item, saved); used.add(saved); }
      }
      let next = 0;
      for (const item of items) {
        if (cells.has(item)) continue;
        while (used.has(next)) next++;
        cells.set(item, next);
        used.add(next);
      }
      for (const [item, cell] of cells) {
        item.dataset.cell = cell;
        item.style.gridColumn = String(cell % layout.cols + 1);
        item.style.gridRow = String(Math.floor(cell / layout.cols) + 1);
      }
      if (arranging) {
        const needed = Math.floor(Math.max(...used) / layout.cols) + 2; // one spare row
        for (let cell = 0; cell < Math.max(needed, layout.rows) * layout.cols; cell++) if (!used.has(cell)) free.push(cell);
      }
    } else {
      for (const item of items) { delete item.dataset.cell; item.style.gridColumn = item.style.gridRow = ''; }
    }
    // Rebuilt only when they change, so a drag over them is not interrupted.
    const shown = [...grid.querySelectorAll(':scope > .dropSlot')];
    const wanted = free.map(c => `${c}/${layout.cols}`).join();
    if (shown.map(x => `${x.dataset.cell}/${x.dataset.cols}`).join() === wanted) continue;
    shown.forEach(x => x.remove());
    for (const cell of free) {
      const slot = document.createElement('div');
      slot.className = 'dropSlot';
      Object.assign(slot.dataset, { cell, cols: layout.cols });
      slot.style.gridColumn = String(cell % layout.cols + 1);
      slot.style.gridRow = String(Math.floor(cell / layout.cols) + 1);
      slot.textContent = `${Math.floor(cell / layout.cols) + 1} · ${cell % layout.cols + 1}`;
      grid.append(slot);
    }
  }
}
const slotKey = item => `${item.parentElement.classList.contains('curveGrid') ? 'curve:' : ''}${item.dataset.sort}:${item.dataset.id}`;

// Moves a card to a place of its grid; whoever was there takes the old one.
function moveToCell(item, cell) {
  if (cell < 0) return;
  const there = [...item.parentElement.children].find(x => x !== item && x.dataset.sort && x.dataset.cell !== undefined && +x.dataset.cell === cell);
  for (const other of item.parentElement.children) if (other.dataset.cell !== undefined && other.dataset.sort) layout.slots[slotKey(other)] = +other.dataset.cell;
  if (there) layout.slots[slotKey(there)] = +item.dataset.cell;
  layout.slots[slotKey(item)] = cell;
  redrawOverview();
}

// Keeps the order now on screen for everything of that kind.
function keepOrder(kind) {
  const items = [...document.querySelectorAll(`#tab-overview [data-sort="${kind}"]`)];
  if (kind === 'section') items.sort((a, b) => a.style.order - b.style.order);
  layout.order[kind] = items.map(x => x.dataset.id);
}

// Puts item where target is, among its neighbours of the same kind.
function moveItem(item, target) {
  const kind = item.dataset.sort;
  if (!target || target === item || target.dataset.sort !== kind || target.parentElement !== item.parentElement) return;
  if (kind === 'section') {
    const order = [...(layout.order.section || ['temps', 'fans', 'gpus'])];
    order.splice(order.indexOf(item.dataset.id), 1);
    order.splice((layout.order.section || ['temps', 'fans', 'gpus']).indexOf(target.dataset.id), 0, item.dataset.id);
    layout.order.section = order;
  } else {
    const all = [...item.parentElement.children];
    all.indexOf(item) < all.indexOf(target) ? target.after(item) : target.before(item);
    keepOrder(kind);
  }
  redrawOverview();
}

function neighbour(item, step) {
  const same = [...item.parentElement.children].filter(x => x.dataset.sort === item.dataset.sort && !x.hidden);
  if (item.dataset.sort === 'section') same.sort((a, b) => a.style.order - b.style.order);
  return same[same.indexOf(item) + step];
}

$('tab-overview').addEventListener('click', e => {
  const b = e.target.closest('[data-move]');
  if (!b) return;
  const item = b.closest('[data-sort]');
  if (item.dataset.cell !== undefined) moveToCell(item, +item.dataset.cell + +b.dataset.move);
  else moveItem(item, neighbour(item, +b.dataset.move));
});
let dragged = null;
$('tab-overview').addEventListener('dragstart', e => {
  dragged = arranging ? e.target.closest('[data-sort]') : null;
  if (dragged) e.dataTransfer.setData('text/plain', dragged.dataset.id);
});
const dropTarget = el => {
  for (let t = el.closest('[data-sort]'); t; t = t.parentElement.closest('[data-sort]')) {
    if (t !== dragged && t.dataset.sort === dragged.dataset.sort && t.parentElement === dragged.parentElement) return t;
  }
  return null;
};
const freeSlot = el => {
  const slot = el.closest?.('.dropSlot');
  return slot && slot.parentElement === dragged.parentElement ? slot : null;
};
const clearOver = () => document.querySelectorAll('.over').forEach(x => x.classList.remove('over'));
$('tab-overview').addEventListener('dragover', e => {
  if (!dragged) return;
  const target = freeSlot(e.target) || dropTarget(e.target);
  clearOver();
  if (!target) return;
  e.preventDefault();
  target.classList.add('over');
});
$('tab-overview').addEventListener('dragend', clearOver);
$('tab-overview').addEventListener('drop', e => {
  if (!dragged) return;
  e.preventDefault();
  clearOver();
  const slot = freeSlot(e.target), target = dropTarget(e.target);
  if (slot) moveToCell(dragged, +slot.dataset.cell);
  else if (target && target.dataset.cell !== undefined && dragged.dataset.cell !== undefined) moveToCell(dragged, +target.dataset.cell);
  else if (target) moveItem(dragged, target);
  dragged = null;
});

$('layoutBtn').addEventListener('click', () => { arranging = !arranging; redrawOverview(); });
$('layoutCols').addEventListener('click', e => { if (e.target.dataset.cols !== undefined) { layout.cols = +e.target.dataset.cols; redrawOverview(); } });
$('layoutRows').addEventListener('click', e => { if (e.target.dataset.rows !== undefined) { layout.rows = +e.target.dataset.rows; redrawOverview(); } });
$('layoutDone').addEventListener('click', () => { arranging = false; redrawOverview(); });
document.addEventListener('keydown', e => { if (e.key === 'Escape' && arranging) { arranging = false; redrawOverview(); } });
addEventListener('resize', () => placeCards());
$('layoutShape').addEventListener('click', e => { if (e.target.dataset.shape) { layout.shape = e.target.dataset.shape; redrawOverview(); } });
$('layoutCompact').addEventListener('change', e => { layout.compact = e.target.checked; redrawOverview(); });
$('layoutReset').addEventListener('click', () => { layout = { ...layoutDefaults, order: {}, slots: {} }; redrawOverview(); });
// Once the tab has changed: what was hidden could not be placed or measured.
$('nav').addEventListener('click', () => setTimeout(() => { if ($('tab-overview').classList.contains('active') && cfg && status) { placeCards(); drawFanCharts(); } }));
applyLayout();
