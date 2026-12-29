// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Case layout: the fans PFC detected, put by the user where they are. The case
// is seen from its left side, rear to the left and front to the right.
let picked = null; // id of the fan being placed or edited

const upright = (x, ys, h) => ys.map(y => [x, y, 22, h]);
const flat = (y, xs, w) => xs.map(x => [x, y, w, 22]);
// Every place a fan can be: x, y, width and height of each slot.
const zones = {
  rear: upright(84, [92, 172], 72),
  top: flat(62, [150, 252, 354], 94),
  front: upright(534, [62, 140, 218, 296], 70),
  bottom: flat(346, [222, 324, 426], 94),
  side: [[448, 108, 48, 48], [448, 180, 48, 48], [448, 252, 48, 48]],
  inside: [[192, 122, 18, 76], [292, 122, 18, 76], [404, 122, 18, 76]],
};
// Which way the outside is, seen from each wall.
const outward = { front: [1, 0], rear: [-1, 0], top: [0, -1], bottom: [0, 1] };

const layoutFans = () => cfg.fans.map((f, i) => ({ f, i })).filter(({ f }) => f.kind !== 'pump' && f.enabled);

// The slots each placed fan covers: its own first, the next free one if taken.
function occupancy() {
  const taken = Object.fromEntries(Object.keys(zones).map(z => [z, []]));
  const slots = new Map();
  layoutFans().filter(({ f }) => zones[f.position]).sort((a, b) => (a.f.slot || 0) - (b.f.slot || 0)).forEach(({ f }) => {
    const size = zones[f.position].length, mine = [];
    for (let k = 0; k < size && mine.length < (f.fan_count || 1); k++) {
      const s = ((f.slot || 0) + k) % size;
      if (!taken[f.position][s]) { taken[f.position][s] = f; mine.push(s); }
    }
    slots.set(f.id, mine);
  });
  return { taken, slots };
}

const flowClass = f => (f.airflow === 'intake' ? 'in' : f.airflow === 'exhaust' ? 'out' : 'none');

function slotShape(zone, s, f, number) {
  const [x, y, w, h] = zones[zone][s];
  const cx = x + w / 2, cy = y + h / 2;
  const round = zone === 'side';
  const name = `${positions[zone].name} ${s + 1}`;
  if (!f) {
    return html`<g class="slot empty" data-slot="${zone}:${s}" tabindex="0" role="button" aria-label="Empty place, ${name}">
      ${round ? html`<circle cx="${cx}" cy="${cy}" r="${w / 2}" />` : html`<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="5" />`}
      <text x="${cx}" y="${cy + 5}">+</text><title>${name}</title></g>`;
  }
  let flow = '';
  if (outward[zone] && f.airflow) {
    const [dx, dy] = outward[zone], out = f.airflow === 'exhaust' ? 1 : -1;
    const reach = 40, ux = dx * out, uy = dy * out; // the way the air goes
    const x2 = cx + ux * reach, y2 = cy + uy * reach;
    flow = html`<g class="flow ${status?.fans?.some(s2 => s2.id === f.id && s2.rpm > 0) ? 'moving' : ''}"><line x1="${cx - ux * reach}" y1="${cy - uy * reach}" x2="${x2}" y2="${y2}" />
      <path d="M${x2 + ux * 7} ${y2 + uy * 7}L${x2 - uy * 6} ${y2 + ux * 6}L${x2 + uy * 6} ${y2 - ux * 6}Z" /></g>`;
  }
  let radiator = '';
  if (f.radiator && outward[zone]) {
    const [dx, dy] = outward[zone];
    const [rx, ry, rw, rh] = dx ? [dx > 0 ? x - 12 : x + w + 3, y, 9, h] : [x, dy > 0 ? y - 12 : y + h + 3, w, 9];
    radiator = html`<rect class="fins" x="${rx}" y="${ry}" width="${rw}" height="${rh}" />`;
  }
  return html`<g class="slot used ${flowClass(f)} ${picked === f.id ? 'picked' : ''}" data-slot="${zone}:${s}" data-id="${f.id}" tabindex="0" role="button" aria-label="${f.name}, ${name}">
    ${radiator}${flow}
    ${round ? html`<circle class="body" cx="${cx}" cy="${cy}" r="${w / 2}" />` : html`<rect class="body" x="${x}" y="${y}" width="${w}" height="${h}" rx="5" />`}
    <circle class="badge" cx="${cx}" cy="${cy}" r="10" /><text x="${cx}" y="${cy + 4}">${number}</text>
    <title>${f.name} · ${name}${f.airflow ? (f.airflow === 'intake' ? ' · air in' : ' · air out') : ''}</title></g>`;
}

function caseDrawing() {
  const { taken } = occupancy();
  const number = new Map(layoutFans().map(({ f }, n) => [f.id, n + 1]));
  return html`<svg class="casebox" viewBox="0 0 640 430" aria-label="Case seen from its left side">
    <defs><pattern id="finPattern" width="4" height="4" patternUnits="userSpaceOnUse"><path d="M0 0L4 4M4 0L0 4" class="finLine" /></pattern></defs>
    <rect class="shell" x="72" y="50" width="496" height="330" rx="16" />
    <g class="parts"><rect x="126" y="100" width="262" height="200" rx="6" /><rect x="216" y="128" width="72" height="66" rx="6" />
      <rect x="140" y="236" width="270" height="30" rx="5" /><rect x="84" y="312" width="126" height="56" rx="6" />
      <text x="252" y="165">CPU</text><text x="275" y="255">GPU</text><text x="147" y="345">PSU</text></g>
    <g class="sides"><text x="320" y="16">TOP</text><text x="320" y="425">BOTTOM</text><text x="22" y="216" transform="rotate(-90 22 216)">REAR</text><text x="620" y="216" transform="rotate(90 620 216)">FRONT</text><text x="472" y="322">SIDE PANEL</text></g>
    ${Object.entries(zones).map(([zone, list]) => list.map((_, s) => slotShape(zone, s, taken[zone][s], number.get(taken[zone][s]?.id))))}
  </svg>`;
}

function fanEditor() {
  const found = layoutFans().find(({ f }) => f.id === picked);
  if (!found) return '<p class="muted">Pick a fan below, then click the place where it is. You can also drag it there.</p>';
  const { f, i } = found;
  const way = v => html`<button type="button" data-way="${v}" class="${f.airflow === v ? 'active' : ''}">${v === 'intake' ? 'Air in' : 'Air out'}</button>`;
  return html`<strong>${f.name}</strong>${!zones[f.position]
    ? html`<span class="muted">Click the place in the drawing where it is.</span>`
    : html`<span class="muted">Position: ${positions[f.position].name}</span>
      ${f.position === 'inside' ? html`<span class="muted">Moves air inside the case only</span>` : html`<span class="segmented compact">${way('intake')}${way('exhaust')}</span>`}
      <span class="row">Fans on this connector <button type="button" data-count="-1">−</button><b>${f.fan_count || 1}</b><button type="button" data-count="1">+</button></span>
      <label class="row"><input type="checkbox" data-radiator ${f.radiator ? 'checked' : ''} /> On a radiator</label>
      <button type="button" data-unplace>Take out of the drawing</button>`}
    <button type="button" data-act="findFan" data-i="${i}" title="This fan runs at full speed for 15 seconds so you can see which one it is">Find it: full speed 15 s</button>`;
}

function fanList() {
  const { slots } = occupancy();
  return layoutFans().map(({ f }, n) => {
    const where = !zones[f.position] ? 'not placed' : !slots.get(f.id)?.length ? `${positions[f.position].name}: no room` :
      `${positions[f.position].name}${f.airflow ? (f.airflow === 'intake' ? ' · in' : ' · out') : ''}${f.fan_count > 1 ? ` · ×${f.fan_count}` : ''}`;
    return html`<button type="button" class="fanChip ${flowClass(f)} ${picked === f.id ? 'picked' : ''}" data-pick="${f.id}" draggable="true">
      <i>${n + 1}</i><span><b>${f.name}</b><span class="muted">${where}</span></span></button>`;
  });
}

function renderLayout() {
  if (!layoutFans().length) {
    $('caseDiagram').innerHTML = '<p class="muted">No fans yet: run the All-in-one setup above.</p>';
    return;
  }
  $('caseDiagram').innerHTML = html`<div class="caseLayout"><div>${new Markup(String(caseDrawing()))}
      <div class="legend muted"><span class="flowIn">● Air in</span><span class="flowOut">● Air out</span><span>▒ Radiator</span></div></div>
    <div class="fanTray admin">${fanList()}</div></div>
    <div class="fanEditor row wrap admin">${new Markup(String(fanEditor()))}</div>`;
}

// Changes are kept until "Save", like every other setting.
function changeLayout(change) {
  if (!isAdmin() || recording) return;
  const { slots } = occupancy();
  for (const { f } of layoutFans()) if (slots.get(f.id)?.length) f.slot = slots.get(f.id)[0];
  change();
  markDirty();
  renderLayout();
  renderOverview();
  updateLive();
}

function placeFan(id, slot) {
  const f = cfg.fans.find(x => x.id === id);
  if (!f) return;
  const [zone, s] = slot.split(':');
  picked = id;
  changeLayout(() => {
    if (f.position !== zone) f.airflow = positions[zone].way;
    f.position = zone;
    f.slot = +s;
  });
}

function caseClick(e) {
  const f = cfg.fans.find(x => x.id === picked);
  const chip = e.target.closest('[data-pick]');
  if (chip) { picked = picked === chip.dataset.pick ? null : chip.dataset.pick; return renderLayout(); }
  const slot = e.target.closest('[data-slot]');
  if (slot) {
    if (slot.dataset.id) { picked = slot.dataset.id; return renderLayout(); }
    if (f) return placeFan(f.id, slot.dataset.slot);
    return toast('Pick a fan first', true);
  }
  if (!f) return;
  const way = e.target.closest('[data-way]'), count = e.target.closest('[data-count]');
  if (way) changeLayout(() => { f.airflow = way.dataset.way; });
  else if (count) changeLayout(() => { f.fan_count = Math.min(12, Math.max(1, (f.fan_count || 1) + +count.dataset.count)); });
  else if (e.target.closest('[data-unplace]')) changeLayout(() => Object.assign(f, { position: '', airflow: '', slot: 0 }));
}

$('caseDiagram').addEventListener('click', caseClick);
$('caseDiagram').addEventListener('keydown', e => {
  if ((e.key === 'Enter' || e.key === ' ') && e.target.closest('[data-slot]')) { e.preventDefault(); caseClick(e); }
});
$('caseDiagram').addEventListener('change', e => {
  const f = cfg.fans.find(x => x.id === picked);
  if (f && e.target.matches('[data-radiator]')) changeLayout(() => { f.radiator = e.target.checked; });
});
$('caseDiagram').addEventListener('dragstart', e => e.dataTransfer.setData('text/plain', e.target.closest('[data-pick]')?.dataset.pick || ''));
$('caseDiagram').addEventListener('dragover', e => { if (e.target.closest('.slot.empty')) e.preventDefault(); });
$('caseDiagram').addEventListener('drop', e => {
  const slot = e.target.closest('.slot.empty');
  if (!slot) return;
  e.preventDefault();
  placeFan(e.dataTransfer.getData('text/plain'), slot.dataset.slot);
});
