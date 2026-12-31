// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Subprofiles of Custom: the fans in groups, each group with its own curve or
// speed. A fan is in one group of a subprofile at most.
let draft = null; // the subprofile being edited
const openResponse = new Set(); // whose response settings are unfolded

const profileList = () => cfg.cooling_profiles || [];
const profileFans = () => cfg.fans.filter(f => f.enabled && !['nouveau', 'amdgpu'].includes(f.driver));
const fanById = id => cfg.fans.find(f => f.id === id);
const fanLabel = id => fanById(id)?.name || id;
const isPump = id => fanById(id)?.kind === 'pump';
const unassigned = () => profileFans().filter(f => !draft.groups.some(g => g.fans.includes(f.id)));
// A pump is never in a group with fans.
const fits = (group, id) => !group.fans.length || isPump(group.fans[0]) === isPump(id);

const newCurveFor = () => ({
  combine_mode: 'max', sources: [], response_s: 8, hysteresis_c: 3, ramp_up_pct_per_s: 15, ramp_down_pct_per_s: 2,
  points: [{ temp_c: 45, pwm: 25 }, { temp_c: 60, pwm: 40 }, { temp_c: 70, pwm: 65 }, { temp_c: 80, pwm: 100 }],
});

const savedCurves = () => cfg.curves.filter(c => !c.profile && !c.id.startsWith('cp-') && !c.id.startsWith('gpu-'));
const linked = g => !g.curve && savedCurves().find(c => c.id === g.curve_id);

function newGroup(fans = []) {
  const pump = fans.length && isPump(fans[0]);
  const name = pump ? 'AIO pump' : fans.length === 1 ? fanLabel(fans[0]) : `Group ${draft.groups.length + 1}`;
  return pump ? { name, fans, mode: 'manual', manual_pwm: 55 } : { name, fans, mode: 'curve', manual_pwm: 40, auto_sensors: true, curve: newCurveFor() };
}

function renderProfileList() {
  const active = status.preset === 'custom' ? cfg.cooling_profile : '';
  paint($('profileList'), profileList().length ? html`${profileList().map(p => html`<div>
      <span><b>${p.name}</b>${p.id === active ? html` <span class="tag">In use</span>` : ''}<br><span class="muted">${p.groups.map(g => `${g.name} (${g.fans.length})`).join(' · ')}</span></span>
      <span class="row admin">${p.id === active ? '' : html`<button data-act="useSubprofile" data-id="${p.id}">Use</button>`}<button data-act="editProfile" data-id="${p.id}">Edit</button><button class="danger" data-act="deleteProfile" data-id="${p.id}">Delete</button></span></div>`)}`
    : html`<div class="muted">No subprofiles yet. Make one below, or from a recording in Sessions.</div>`);
}

// A small picture of a group's curve, 20 to 100 °C.
function sparkline(points) {
  const x = t => (Math.min(100, Math.max(20, t)) - 20) * 3, y = p => 62 - p * .6;
  const sorted = [...points].sort((a, b) => a.temp_c - b.temp_c);
  const line = [`0,${y(sorted[0]?.pwm || 0)}`, ...sorted.map(p => `${x(p.temp_c)},${y(p.pwm)}`), `240,${y(sorted.at(-1)?.pwm || 0)}`].join(' ');
  return html`<svg class="spark" viewBox="0 0 240 64" aria-hidden="true"><polyline points="${line}" /></svg>`;
}

// attr says whose curve it is, for the change handlers: a group or a card.
function sensorChoices(curve, attr) {
  const has = (source, sensor) => curve.sources.some(s => s.source === source && (s.sensor_id || '') === sensor);
  const hidden = new Set(cfg.ui_prefs.hidden_sensors);
  const all = [
    ...status.temps.filter(t => !hidden.has(t.id) || has('host', t.id)).map(t => ['host', t.id, alias('host:' + t.id, t.label)]),
    ['gpus', '', anyGPU()],
    ...vmSensors(has),
  ];
  return all.map(([source, sensor, label]) => html`<label class="row"><input type="checkbox" ${attr} data-source="${source}" data-sensor="${sensor}" ${has(source, sensor) ? 'checked' : ''}/> ${label}</label>`);
}

// The same settings any curve has: how calmly it reacts.
function responseSettings(curve, attr, key) {
  const num = (label, name, help) => html`<label data-help="${help}">${label}</label><input type="number" step="any" min="0" ${attr} data-key="${name}" value="${curve[name] || 0}" />`;
  return html`<details data-response="${key}" ${openResponse.has(key) ? 'open' : ''}><summary>Response and hysteresis</summary><div class="pair">
    <label data-help="With more than one temperature: follow the hottest one or their average.">Several sensors</label><select ${attr} data-key="combine_mode">${option('max', 'Use the hottest', curve.combine_mode)}${option('avg', 'Use the average', curve.combine_mode)}</select>
    ${num('Response time (s)', 'response_s', 'Short temperature spikes are averaged over this time. Longer is calmer.')}
    ${num('Hysteresis (°C)', 'hysteresis_c', 'The temperature must drop this much before the fan slows down, so it does not keep changing.')}
    ${num('Speed up (% per s)', 'ramp_up_pct_per_s', '0 is immediate')}
    ${num('Slow down (% per s)', 'ramp_down_pct_per_s', '0 is immediate')}
  </div></details>`;
}

// Sets one response setting of a curve from its field.
function setResponse(curve, key, value) {
  if (key === 'combine_mode') curve.combine_mode = value;
  else curve[key] = Math.min(key === 'response_s' ? 120 : 100, Math.max(0, +value || 0));
}
const responseKeys = ['combine_mode', 'response_s', 'hysteresis_c', 'ramp_up_pct_per_s', 'ramp_down_pct_per_s'];

// After a point changes: rows stay in order of temperature, and the others give
// way so that the curve never goes down as it gets hotter.
function settle(points, moved) {
  points.sort((a, b) => a.temp_c - b.temp_c);
  const at = points.indexOf(moved);
  points.forEach((p, i) => { p.pwm = i < at ? Math.min(p.pwm, moved.pwm) : i > at ? Math.max(p.pwm, moved.pwm) : p.pwm; });
}

// A new point halfway to the next one, or just past the last.
function insertPoint(points, k) {
  const a = points[k], b = points[k + 1];
  points.splice(k + 1, 0, b ? { temp_c: Math.round((a.temp_c + b.temp_c) / 2), pwm: Math.round((a.pwm + b.pwm) / 2) }
    : { temp_c: Math.min(100, a.temp_c + 5), pwm: a.pwm });
}

function curvePointRows(points, attr, remove, insert) {
  return points.map((p, k) => html`<div class="point"><input type="number" min="20" max="100" ${attr} data-point="${k}" data-key="temp_c" value="${p.temp_c}" aria-label="Temperature" /><span>°C →</span>
    <input type="number" min="0" max="100" ${attr} data-point="${k}" data-key="pwm" value="${p.pwm}" aria-label="Power" /><span>%</span>
    <button type="button" class="ghost" data-act="${insert}" ${attr} data-point="${k}" title="New point after this one">+</button>
    <button type="button" class="ghost danger" data-act="${remove}" ${attr} data-point="${k}" title="Remove point">×</button></div>`);
}

function groupCard(g, i) {
  const free = unassigned().filter(f => fits(g, f.id));
  const curve = g.mode === 'curve', shared = curve && linked(g);
  return html`<div class="group-card">
    <div class="row between"><input class="groupName" data-g="${i}" data-key="name" value="${g.name}" maxlength="40" aria-label="Group name" />
      <button type="button" class="ghost danger" data-act="removeGroup" data-g="${i}" title="Remove this group; its fans are left without one">×</button></div>
    <div class="row wrap chips">${g.fans.map(id => html`<button type="button" class="chip" data-act="takeOut" data-g="${i}" data-id="${id}" title="Take out of the group">${fanLabel(id)} ×</button>`)}
      ${free.length ? html`<select data-g="${i}" data-key="add" aria-label="Add a fan to this group">${option('', '+ Add fan', '')}${free.map(f => option(f.id, f.name, ''))}</select>` : ''}</div>
    <div class="row wrap"><select data-g="${i}" data-key="mode" aria-label="How the group is controlled">${option('curve', 'Follow a curve', g.mode)}${option('manual', 'Fixed speed', g.mode)}</select>
      ${curve ? '' : html`<label class="row"><input type="number" min="0" max="100" data-g="${i}" data-key="manual_pwm" value="${g.manual_pwm || 0}" aria-label="Speed %" /> %</label>`}</div>
    ${curve && savedCurves().length ? html`<label class="row">Curve <select data-g="${i}" data-key="curve_id">${option('', 'Its own', shared ? shared.id : '')}${savedCurves().map(c => option(c.id, c.name, shared ? shared.id : ''))}</select></label>` : ''}
    ${shared ? html`${sparkline(shared.points)}<button type="button" class="link" data-act="openCurve" data-id="${shared.id}">Edit this curve</button>` : ''}
    ${curve && !shared ? html`${sparkline(g.curve.points)}
      <div class="points">${curvePointRows(g.curve.points, html`data-g="${i}"`, 'removeGroupPoint', 'insertGroupPoint')}
        <button type="button" class="link" data-act="addGroupPoint" data-g="${i}">+ point</button></div>
      <details data-response="gs${i}" ${openResponse.has(`gs${i}`) ? 'open' : ''}><summary>Sensors: ${g.auto_sensors ? 'automatic' : `${g.curve.sources.length} chosen`}</summary>
        <label class="row"><input type="checkbox" data-g="${i}" data-key="auto_sensors" ${g.auto_sensors ? 'checked' : ''} /> <span data-help="The processor for a CPU cooler or radiator; processor and graphics cards for the rest.">Automatic sensors</span></label>
        ${g.auto_sensors ? '' : html`<div class="sensorList">${sensorChoices(g.curve, html`data-g="${i}"`)}</div>`}</details>
      ${responseSettings(g.curve, html`data-g="${i}"`, `g${i}`)}` : ''}
  </div>`;
}

function renderEditor() {
  const box = $('profileEditor');
  $('profileNew').hidden = Boolean(draft);
  if (!draft) return paint(box, '');
  const left = unassigned();
  paint(box, html`<label class="field">Subprofile name<input id="draftName" value="${draft.name}" maxlength="40" placeholder="Game, program or task" /></label>
    ${left.length ? html`<div class="unassigned"><b>Without a group:</b> ${left.map(f => html`<button type="button" class="chip" data-act="ownGroup" data-id="${f.id}" title="Make a group for it">${f.name} +</button>`)}</div>` : ''}
    <div class="groups">${draft.groups.map(groupCard)}</div>
    <div class="row wrap"><button type="button" data-act="addGroup">+ Group</button><span class="spacer"></span>
      <button type="button" data-act="cancelProfile">Cancel</button><button type="button" data-act="saveDraft">Save</button>
      <button type="button" class="primary" data-act="useDraft">Save and use</button></div>`);
}

function renderSubprofiles() {
  renderProfileList();
  // What is being typed is not redrawn under the cursor.
  if (!$('profileEditor').contains(document.activeElement)) renderEditor();
}

async function openDraft(path) {
  draft = await api(path);
  openResponse.clear();
  draft.name ||= '';
  draft.groups ||= [];
  for (const g of draft.groups) if (g.mode === 'curve' && !linked(g)) g.curve ||= newCurveFor();
  showSubprofiles();
}

function showSubprofiles() {
  showTab('settings');
  showSub('profiles');
  renderEditor();
  $('subprofiles').scrollIntoView({ behavior: 'smooth' });
}

const ready = () => {
  if (locked()) return false;
  if (dirty || pendingPreset) { toast('Save or discard your changes first', true); return false; }
  return true;
};

actions.newSuggested = () => attempt(() => openDraft('/api/v1/profiles/draft?from=suggested'));
actions.newCurrent = () => attempt(() => openDraft('/api/v1/profiles/draft?from=current'));
actions.newEmpty = () => { draft = { name: '', groups: [] }; showSubprofiles(); };
actions.newProfile = actions.newSuggested;
actions.editProfile = b => attempt(() => openDraft(`/api/v1/profiles/${b.dataset.id || cfg.cooling_profile}`));
actions.cancelProfile = () => { draft = null; renderEditor(); };
actions.useSubprofile = b => ready() && attempt(async () => { await api(`/api/v1/profiles/${b.dataset.id}/apply`, {}); await load(); }, 'Subprofile in use');
actions.deleteProfile = b => {
  const p = profileList().find(x => x.id === b.dataset.id);
  if (!p || !ready() || !confirm(`Delete the subprofile "${p.name}"? The fans keep what they do now.`)) return;
  attempt(async () => {
    await request(`/api/v1/profiles/${p.id}`, { method: 'DELETE' }).then(r => { if (!r.ok) throw new Error('Could not delete'); });
    if (draft?.id === p.id) draft = null;
    await load();
  });
};

actions.openCurve = b => {
  curveId = b.dataset.id;
  showSub('curves');
  renderCooling();
  $('curveSelect').closest('.card').scrollIntoView({ behavior: 'smooth' });
};

const change = fn => { fn(); renderEditor(); };
actions.addGroup = () => change(() => draft.groups.push(newGroup()));
actions.ownGroup = b => change(() => draft.groups.push(newGroup([b.dataset.id])));
actions.removeGroup = b => change(() => draft.groups.splice(+b.dataset.g, 1));
actions.takeOut = b => change(() => { const g = draft.groups[+b.dataset.g]; g.fans = g.fans.filter(id => id !== b.dataset.id); });
actions.addGroupPoint = b => change(() => {
  const points = draft.groups[+b.dataset.g].curve.points, last = points.at(-1) || { temp_c: 40, pwm: 30 };
  points.push({ temp_c: Math.min(100, last.temp_c + 5), pwm: Math.min(100, last.pwm) });
});
actions.insertGroupPoint = b => change(() => insertPoint(draft.groups[+b.dataset.g].curve.points, +b.dataset.point));
actions.removeGroupPoint = b => change(() => {
  const points = draft.groups[+b.dataset.g].curve.points;
  if (points.length > 1) points.splice(+b.dataset.point, 1);
});

async function saveDraft(apply) {
  if (!ready()) return;
  if (!draft.name.trim()) return toast('Give the subprofile a name', true);
  if (unassigned().length) return toast(`Every fan needs a group: ${unassigned().map(f => f.name).join(', ')}`, true);
  await attempt(async () => {
    await api('/api/v1/profiles', { ...draft, apply });
    draft = null;
    await load();
  }, apply ? 'Subprofile saved and in use' : 'Subprofile saved');
}
actions.saveDraft = () => saveDraft(false);
actions.useDraft = () => saveDraft(true);

$('profileEditor').addEventListener('toggle', e => {
  const i = e.target.dataset?.response;
  if (i !== undefined) e.target.open ? openResponse.add(i) : openResponse.delete(i);
}, true);
$('sections').addEventListener('toggle', e => {
  const i = e.target.dataset?.response;
  if (i !== undefined) e.target.open ? openResponse.add(i) : openResponse.delete(i);
}, true);
$('profileEditor').addEventListener('input', e => { if (e.target.id === 'draftName') draft.name = e.target.value; });
$('profileEditor').addEventListener('change', e => {
  const { g, key, point, source, sensor } = e.target.dataset;
  if (g === undefined) return;
  const group = draft.groups[+g];
  if (source !== undefined) {
    group.curve.sources = group.curve.sources.filter(s => !(s.source === source && (s.sensor_id || '') === sensor));
    if (e.target.checked) group.curve.sources.push({ source, sensor_id: sensor });
    return;
  }
  if (point !== undefined) {
    const moved = group.curve.points[+point];
    moved[key] = Math.min(100, Math.max(key === 'temp_c' ? 20 : 0, Math.round(+e.target.value || 0)));
    settle(group.curve.points, moved);
  }
  else if (key === 'name') group.name = e.target.value;
  else if (key === 'curve_id') {
    const from = linked(group);
    if (e.target.value) Object.assign(group, { curve_id: e.target.value, curve: null, auto_sensors: false });
    else Object.assign(group, { curve_id: '', curve: from ? structuredClone(from) : newCurveFor(), auto_sensors: !from });
  }
  else if (key === 'add') { if (e.target.value) group.fans.push(e.target.value); }
  else if (key === 'manual_pwm') group.manual_pwm = Math.min(100, Math.max(0, Math.round(+e.target.value || 0)));
  else if (key === 'auto_sensors') group.auto_sensors = e.target.checked;
  else if (responseKeys.includes(key)) setResponse(group.curve, key, e.target.value);
  else if (key === 'mode') {
    group.mode = e.target.value;
    if (group.mode === 'curve' && !group.curve && !linked(group)) Object.assign(group, { curve: newCurveFor(), auto_sensors: true });
  }
  e.target.blur();
  delete $('profileEditor').dataset.shown; // what was typed may have been corrected
  renderEditor();
});
