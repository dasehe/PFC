// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Overview: temperatures, fans, guest GPUs, sensors and calibration progress.
let openFans = new Set(), gpuKeys = '';

const option = (value, label, current) => html`<option value="${value}" ${value === current ? 'selected' : ''}>${label}</option>`;
const alias = (key, fallback) => cfg.ui_prefs.sensor_aliases[key] || fallback;

// Measured speed for each duty, as recorded by the calibration.
function drawCalibration(box) {
  const table = cfg.fans[+box.dataset.cal]?.rpm_table;
  if (!table || table.length < 2) return;
  drawChart(box, [{ name: 'Speed', color: 'var(--accent)', points: table.map(p => [p.pwm, p.rpm]) }],
    { x0: 0, x1: 100, height: 110, unit: ' RPM', label: x => `At ${Math.round(x)} % power`, when: x => `${Math.round(x)} %` });
}

const kindName = k => (k === 'pump' ? 'AIO pump' : k === 'cpu' ? 'CPU cooler' : 'Fan');

// Where a fan can be in a case, and which way it usually blows there.
const positions = {
  front: { name: 'Front', way: 'intake' }, bottom: { name: 'Bottom', way: 'intake' }, side: { name: 'Side', way: 'intake' },
  top: { name: 'Top', way: 'exhaust' }, rear: { name: 'Rear', way: 'exhaust' },
  inside: { name: 'Inside (CPU cooler, fan wall)', way: '' },
};

// Estimated case pressure, shown with the temperatures.
function pressureTile() {
  const a = status.airflow;
  if (!a) return '';
  const word = { positive: 'Positive', neutral: 'Neutral', negative: 'Negative' }[a.balance];
  const note = a.balance === 'negative' ? (cfg.airflow_goal ? (a.short ? 'intakes at their limit' : 'raising the intakes') : 'dust is drawn in') : a.balance === 'neutral' ? 'about even' : 'dust stays at the filters';
  return html`<div class="tile ${a.balance === 'negative' ? 'warnTile' : ''}"><div class="tileHead"><span class="muted">Case pressure (estimate)</span></div>
    <b>${word}</b><span class="muted">in ${a.in} · out ${a.out} RPM · ${note}</span></div>`;
}

// The settings of one fan, folded. fold tells apart the same fan shown in
// another view, which keeps its own open state.
function fanSettings(f, i, fold = '') {
  const label = (text, help) => html`<label data-help="${help}">${text}</label>`;
  const field = (text, help, key, value = f[key] ?? 0) =>
    html`${label(text, help)}<input data-fan="${i}" data-key="${key}" type="number" min="0" max="100" value="${value}" />`;
  return html`
    <details class="admin lockable" data-fan-details="${fold}${f.id}" ${openFans.has(fold + f.id) ? 'open' : ''}>
      <summary>${fold ? f.name : 'Settings'}</summary>
      ${f.rpm_table?.length > 1 ? html`<div class="muted">Measured speed (RPM) at each power</div><div data-cal="${i}"></div>` : ''}
      <div class="pair">
        ${label('Name', 'Any name that helps you recognise it.')}<input data-fan="${i}" data-key="name" value="${f.name}" />
        ${label('Type', 'AIO pump: the liquid must always move. It is never stopped or driven below 30 % (35 % by default), calibration does not try to stop it, it has its own curve, and if it reads 0 RPM it goes to 100 % with an alarm. A fan may stop.')}<select data-fan="${i}" data-key="kind">${option('fan', 'Fan', f.kind || 'fan')}${option('cpu', 'CPU cooler, never stops', f.kind)}${option('pump', 'AIO pump, never stops', f.kind)}</select>
        ${label('Enabled', 'Off: PFC leaves this fan to the motherboard.')}<input type="checkbox" data-fan="${i}" data-key="enabled" ${f.enabled ? 'checked' : ''} />
      </div>
      <details class="more" data-fan-details="${fold}more:${f.id}" ${openFans.has(`${fold}more:${f.id}`) ? 'open' : ''}>
        <summary>Advanced</summary>
        <div class="pair">
        ${field('Minimum %', 'Never goes below this, whatever the curve says.', 'min_pwm')}
        ${field('Maximum %', 'Never goes above this, for example to limit noise.', 'max_pwm')}
        ${field('Starts at %', 'Measured: the power it needs to start from standstill. It gets this push when it must start.', 'start_pwm')}
        ${field('Stops below %', 'Measured: under this power a spinning fan stops. 0 means it never stops.', 'stop_pwm')}
        ${field('Slowest up to %', 'Measured: below this power it does not spin any slower. 0 % of a curve starts here.', 'eff_min_pwm')}
        ${field('Full speed from %', 'Measured: more power than this makes it no faster. 100 % of a curve ends here.', 'eff_max_pwm', f.eff_max_pwm || 100)}
        ${label('Position', 'Where in the case it is. It sets which way it usually blows.')}<select data-fan="${i}" data-key="position">${option('', 'Not said', f.position || '')}${Object.entries(positions).map(([v, p]) => option(v, p.name, f.position))}</select>
        ${label('Airflow', 'Into the case or out of it. Change it if yours is mounted the other way.')}<select data-fan="${i}" data-key="airflow">${option('', 'Not said', f.airflow || '')}${option('intake', 'Intake (into the case)', f.airflow)}${option('exhaust', 'Exhaust (out of the case)', f.airflow)}</select>
        ${f.kind === 'pump' ? '' : html`${label('Fans on this connector', 'Three fans on one header move three times the air.')}<input data-fan="${i}" data-key="fan_count" type="number" min="1" max="12" value="${f.fan_count || 1}" />
        ${label('On a radiator', 'Fans blowing through a radiator move less air.')}<input type="checkbox" data-fan="${i}" data-key="radiator" ${f.radiator ? 'checked' : ''} />`}
        </div>
      </details>
      <div class="row wrap">
        <button data-act="calibrate" data-id="${f.id}">Calibrate</button>
        <button data-act="removeFan" data-i="${i}" class="danger">Remove</button>
      </div>
    </details>`;
}

function fanCard(f, i, folded = false) {
  return html`<div class="card" id="card-${i}" ${folded ? 'hidden' : ''} ${sortable('fan', f.id)}>${movers('fan', f.name)}
    <div class="row between"><h2>${f.name}</h2><span class="tag">${kindName(f.kind)}${f.enabled ? '' : ' · off'}</span></div>
    <div class="row between"><span class="big" id="rpm-${i}">–</span><span id="pwm-${i}" class="muted"></span></div>
    <div class="bar"><i id="bar-${i}"></i></div>
    <div class="muted" id="src-${i}"></div>
    <div class="error" id="err-${i}"></div>
    <div class="row admin"><button class="lockable" data-act="findFan" data-i="${i}" id="find-${i}" title="This fan runs at full speed for 15 seconds while the others stop (a pump stays at its minimum)">Find it: full speed 15 s</button></div>
    <div id="live-${i}" class="plot"></div>
    <div class="muted calib">${f.calibration || 'Not calibrated yet'}</div>
    ${fanSettings(f, i)}
  </div>`;
}

// What each behaviour is for; the figures are those of the presets (presets.go).
const behaviours = {
  quiet: 'Silence first, for everyday use. Fans stay at 20 % up to 50 °C, react calmly (15 s) and reach 100 % at 83 °C.',
  balanced: 'Noise and temperature in balance, recommended. 25 % up to 45 °C, reacts in 8 s, 100 % at 82 °C.',
  performance: 'Cooling first, for long heavy loads; louder. At least 40 %, reacts in 3 s, 100 % already at 75 °C.',
  custom: 'Your own setups: fans in groups, each with its own curve or speed.',
};

const title = name => (name ? name[0].toUpperCase() + name.slice(1) : '');

// The subprofiles of Custom, next to the behaviour.
function renderCoolingProfiles() {
  const list = profileList(), show = (pendingPreset || status.preset) === 'custom' && status.mode !== 'bios' && cfg.fans.length > 0;
  $('profileGroup').hidden = !show;
  const markup = String(html`${cfg.cooling_profile ? '' : option('', list.length ? 'Choose…' : 'None yet', '')}${list.map(p => option(p.id, p.name, cfg.cooling_profile))}`);
  const select = $('coolingProfile');
  if (select.dataset.shown !== markup && document.activeElement !== select) [select.innerHTML, select.dataset.shown] = [markup, markup];
  $('editProfile').hidden = !cfg.cooling_profile;
  renderSubprofiles();
}

$('coolingProfile').addEventListener('change', e => {
  if (!e.target.value || !ready()) return;
  attempt(async () => { await api(`/api/v1/profiles/${e.target.value}/apply`, {}); await load(); }, 'Subprofile in use');
});

// The fans, under the groups of the subprofile in use. Each group folds, and
// stays folded in this browser.
const folded = new Set(JSON.parse(localStorage.getItem('pfc.folded') || '[]'));

function fanCards() {
  const p = status.preset === 'custom' && profileList().find(x => x.id === cfg.cooling_profile);
  const all = arranged('fan', cfg.fans.map((f, i) => ({ f, i })), x => x.f.id);
  if (!p || layout.shape === 'flat') return html`<div class="cardGrid">${all.map(({ f, i }) => fanCard(f, i))}</div>`;
  const group = (key, name, how, members) => {
    const shut = folded.has(key);
    return html`<section class="groupBlock" ${sortable('group', key)}><h3 class="groupHead">${movers('group', name)}<button type="button" class="ghost" data-act="foldGroup" data-key="${key}" aria-expanded="${String(!shut)}">${shut ? '▸' : '▾'} ${name}</button>
      <span class="muted">${how}${shut ? ` · ${members.length} fan${members.length === 1 ? '' : 's'}` : ''}</span></h3><div class="cardGrid">${members.map(({ f, i }) => fanCard(f, i, shut))}</div></section>`;
  };
  const out = arranged('group', p.groups, g => `${p.id}:${g.name}`).map(g => group(`${p.id}:${g.name}`, g.name, g.mode === 'manual' ? `fixed at ${g.manual_pwm} %` : 'curve', all.filter(x => g.fans.includes(x.f.id))));
  const rest = all.filter(x => !p.groups.some(g => g.fans.includes(x.f.id)));
  return html`${out}${rest.length ? group(`${p.id}:`, 'Not in a group', '', rest) : ''}`;
}

actions.foldGroup = b => {
  folded.delete(b.dataset.key) || folded.add(b.dataset.key);
  localStorage.setItem('pfc.folded', JSON.stringify([...folded]));
  renderOverview();
  updateLive();
};

function renderProfiles() {
  const box = $('profiles');
  const ready = cfg.fans.length && cfg.curves.length;
  const active = status.preset;
  const markup = ready ? String(html`${Object.entries(behaviours).map(([name, text]) => html`<div>
      <span><b>${title(name)}</b>${name === active ? html` <span class="tag">In use</span>` : ''}<br><span class="muted">${text}</span></span>
      <span class="row">${name === active ? '' : html`<button data-act="useProfile" data-name="${name}">Use</button>`}<button data-act="calibrateProfile" data-name="${name}">${name === 'custom' ? 'Measure fans' : 'Calibrate'}</button></span></div>`)}`)
    : String(html`<div class="muted">There is no profile yet: no fans or curves. Run the All-in-one setup to create the Automatic mode.</div><div><button class="primary" data-act="openAIO">All-in-one setup</button></div>`);
  if (box.dataset.shown !== markup) [box.innerHTML, box.dataset.shown] = [markup, markup];
}

// ---- live speed of every fan
let liveRange = localStorage.getItem('pfc.liveRange') || '1m', liveSamples = [];
const liveSeconds = { '10s': 10, '30s': 30, '1m': 60, '5m': 300 };
if (!liveSeconds[liveRange]) liveRange = '1m';

function drawFanCharts() {
  drawGroupCharts();
  document.querySelectorAll('#liveRanges button').forEach(b => b.classList.toggle('active', b.dataset.range === liveRange));
  const seen = new Set();
  cfg.fans.forEach((fan, i) => {
    // The history names a fan by its name, adding the id when two share it.
    let key = fan.name || fan.id;
    if (seen.has(key)) key += ` (${fan.id})`;
    seen.add(key);
    const box = $('live-' + i);
    if (!box) return;
    const span = liveSeconds[liveRange], end = liveSamples.at(-1)?.t || 0;
    const points = liveSamples.filter(s => s.rpm?.[key] !== undefined && s.t >= end - span).map(s => [s.t, s.rpm[key]]);
    if (points.length < 2) return (box.innerHTML = '<div class="muted">Collecting data…</div>');
    const range = $('liveRanges').querySelector('.active').textContent;
    // In BIOS mode no curve is followed: show the processor's temperature.
    const temps = liveSamples.filter(s => s.t >= end - span).map(s => [s.t, s.fan_temps?.[key] ?? s.temps?.CPU]).filter(p => p[1] !== undefined);
    const legend = temps.length ? html`<div class="legend muted"><span class="speed">● Speed</span><span class="temp">● Temperature: <b>${Math.round(temps.at(-1)[1])} °C</b></span></div>` : '';
    drawChart(box, [{ name: fan.name, color: 'var(--accent)', points }, { name: 'Temperature', color: 'var(--hot)', points: temps, right: true, unit: ' °C' }], { extra: String(legend), x0: end - span, x1: end, height: layout.compact ? 56 : 96, unit: ' RPM',
      label: t => new Date(t * 1000).toLocaleTimeString(), when: t => t === end ? 'now' : t === end - span ? `−${range}` : '' });
  });
}

async function loadFanCharts() {
  if (!cfg || !status || !cfg.fans.length && !gpuList().length || !$('login').hidden || document.hidden || !$('tab-overview').classList.contains('active')) return;
  liveSamples = (await api('/api/v1/history?range=' + liveRange)).samples;
  drawFanCharts();
}

$('liveRanges').addEventListener('click', e => {
  const range = e.target.dataset.range;
  if (!range) return;
  liveRange = range;
  localStorage.setItem('pfc.liveRange', range);
  drawFanCharts();
  attempt(loadFanCharts);
});

// Charts inside a closed section are drawn when it opens and has a width.
$('sections').addEventListener('toggle', e => e.target.querySelectorAll?.('[data-cal]').forEach(drawCalibration), true);

function renderOverview() {
  // Keep open what is open now: the toggle event may not have arrived yet.
  $('fans').querySelectorAll('[data-fan-details]').forEach(d => (d.open ? openFans.add(d.dataset.fanDetails) : openFans.delete(d.dataset.fanDetails)));
  $('fans').innerHTML = cfg.fans.length ? fanCards() : '<p class="muted">No fans configured.</p>';
  $('liveRanges').hidden = $('rangeLabel').hidden = !cfg.fans.length;
  renderCurvesView();
  drawFanCharts();
  placeCards();
  $('fans').querySelectorAll('details[open] [data-cal]').forEach(drawCalibration);
  $('setupBanner').hidden = cfg.fans.length > 0 || !isAdmin();
  $('biosBanner').hidden = cfg.mode !== 'bios';
  // In BIOS mode the motherboard decides: nothing here applies.
  $('fans').querySelectorAll('input, select, button:not([data-act=foldGroup], [data-move])').forEach(el => { el.disabled = cfg.mode === 'bios'; });
  gpuKeys = '';
}

function gpuList() {
  return Object.values(status.vms || {}).flatMap(vm => (vm.gpus || []).map(g => ({ ...g, vm: vm.vm_name, key: `vm:${vm.vm_name}:${g.id}` })));
}

// A card's own curve, edited on the card itself.
const own = (g, c) => c.curve_id === `gpu-${g.key}` && cfg.curves.find(x => x.id === c.curve_id);
function ownCurve(g, i, curve) {
  const attr = html`data-gpu="${i}"`;
  return html`<div class="admin ownCurve">${sparkline(curve.points)}
    <div class="points">${curvePointRows(curve.points, attr, 'removeGpuPoint', 'insertGpuPoint')}<button type="button" class="link" data-act="addGpuPoint" ${attr}>+ point</button></div>
    <details data-response="s${i}" ${openResponse.has(`s${i}`) ? 'open' : ''}><summary>Sensors: ${curve.sources.length} chosen</summary><div>${sensorChoices(curve, attr)}</div></details>
    ${responseSettings(curve, attr, `r${i}`)}</div>`;
}

// How a card's fan is driven, with its own curve when it has one.
function gpuControl(g, i) {
  const c = (cfg.gpu_controls || []).find(x => x.id === g.key) || { mode: 'auto', fixed_pwm: 50 };
  return g.fan_control === false
      ? html`<p class="muted">Fan control not available: ${g.note || 'not supported'}. The driver manages it.</p>`
      : html`<div class="pair admin">
          <label>Fan control</label><select data-gpu="${i}" data-key="mode">${option('auto', 'Driver (automatic)', c.mode)}${option('fixed', 'Fixed speed', c.mode)}${option('curve', 'Follow a curve', c.mode)}</select>
          ${c.mode === 'fixed' ? html`<label>Speed %</label><input type="number" min="0" max="100" data-gpu="${i}" data-key="fixed_pwm" value="${c.fixed_pwm}" />` : ''}
          ${c.mode === 'curve' ? html`<label>Curve</label><select data-gpu="${i}" data-key="curve_id">${option('own', 'Its own', own(g, c) ? 'own' : '')}${cfg.curves.filter(x => !x.id.startsWith('gpu-') && (!x.profile && !x.id.startsWith('cp-') || x.id === c.curve_id)).map(x => option(x.id, x.name, c.curve_id))}</select>` : ''}
        </div>${c.mode === 'curve' && own(g, c) ? ownCurve(g, i, own(g, c)) : ''}`;
}

// Without headings the graphics cards share the grid of the fans.
const mixedCards = () => layout.shape === 'flat' && fanView === 'cards' && cfg.fans.length > 0;

function renderGPUs(gpus) {
  const mixed = mixedCards(), grid = mixed && $('fans').querySelector('.cardGrid');
  $('fans').querySelectorAll('.gpuCard').forEach(el => el.remove());
  const cards = arranged('gpu', gpus.map((g, i) => ({ g, i })), x => x.g.key).map(({ g, i }) => {
    const control = gpuControl(g, i);
    return html`<div class="card gpuCard" ${grid ? sortable('fan', `gpu:${g.key}`) : sortable('gpu', g.key)}>${movers(grid ? 'fan' : 'gpu', g.name)}<div class="row between"><h2>${g.name}</h2><span class="tag">${g.vm}</span></div>
      <div class="row between"><span class="big" id="gtemp-${i}"></span><span class="muted" id="gfan-${i}"></span></div><div id="glive-${i}" class="plot"></div>${control}</div>`;
  }).join('');
  $('gpus').innerHTML = grid ? '' : cards;
  if (grid) {
    grid.insertAdjacentHTML('beforeend', cards);
    arranged('fan', [...grid.querySelectorAll(':scope > [data-sort]')], el => el.dataset.id).forEach(el => grid.append(el));
  }
  document.querySelectorAll('.gpuCard input, .gpuCard select').forEach(el => { el.disabled = cfg.mode === 'bios'; });
}

function updateLive() {
  const bad = status.fans.filter(f => f.last_error);
  const health = $('health');
  if (status.fail_safe) [health.textContent, health.className] = ['Emergency cooling', 'badge bad'];
  else if (bad.length) [health.textContent, health.className] = [`${bad.length} fan problem${bad.length > 1 ? 's' : ''}`, 'badge warn'];
  else if (cfg.mode === 'bios') [health.textContent, health.className] = ['Motherboard in control', 'badge'];
  else [health.textContent, health.className] = ['All normal', 'badge ok'];

  document.querySelectorAll('#modeSwitch button').forEach(b => {
    b.classList.toggle('active', b.dataset.mode === status.mode);
    b.disabled = !isAdmin();
  });
  document.querySelectorAll('#presetSwitch button').forEach(b => {
    b.classList.toggle('active', b.dataset.preset === (pendingPreset || status.preset));
    b.disabled = !isAdmin() || status.mode === 'bios' || !cfg.fans.length;
  });

  const chosen = pendingPreset || status.preset;
  $('presetHelp').textContent = status.mode === 'bios' ? '' : behaviours[chosen] || '';
  const calibrate = $('calibrateProfile');
  calibrate.hidden = status.mode === 'bios' || !cfg.fans.length;
  calibrate.textContent = chosen === 'custom' ? 'Measure fans' : `Calibrate ${title(chosen)}`;
  renderProfiles();
  renderCoolingProfiles();
  renderCurvesView();
  if (pendingPreset) $('presetHelp').textContent += ' Press Save to apply.';

  const gpus = gpuList();
  renderTiles();

  // While something is being measured, no fan may be driven by hand.
  const measuring = Boolean(status.calibrate?.active || $('progress').dataset.wizard || loadBusy);
  const finding = cfg.fans.findIndex(fan => status.identify && fan.driver === status.identify.driver && fan.device_path === status.identify.device_path && fan.pwm_channel === status.identify.pwm_channel);
  cfg.fans.forEach((fan, i) => {
    $('card-' + i)?.classList.toggle('finding', finding === i);
    $('card-' + i)?.classList.toggle('faded', finding >= 0 && finding !== i);
    if ($('find-' + i)) $('find-' + i).disabled = measuring || cfg.mode === 'bios';
    if ($('find-' + i)) $('find-' + i).textContent = finding === i ? 'Stop: this one is at full speed' : 'Find it: full speed 15 s';
    const f = status.fans.find(x => x.id === fan.id);
    if (!f || !$('rpm-' + i)) return;
    $('rpm-' + i).textContent = `${f.rpm} RPM`;
    $('pwm-' + i).textContent = status.mode === 'bios' ? 'BIOS' : `${f.target_pwm} %`;
    $('bar-' + i).style.width = (status.mode === 'bios' ? 0 : f.target_pwm) + '%';
    $('src-' + i).textContent = typeof f.source_temp_c === 'number' ? `${f.source_temp_c.toFixed(0)} °C · ${f.source_label || ''}` : (f.source_label || '');
    $('err-' + i).textContent = f.last_error || '';
  });

  $('gpuSection').hidden = !gpus.length || fanView === 'curves' || mixedCards();
  const keys = gpus.map(g => g.key + g.fan_control).join();
  if (keys !== gpuKeys) {
    gpuKeys = keys;
    renderGPUs(gpus);
  }
  gpus.forEach((g, i) => {
    $('gtemp-' + i).textContent = `${g.temp_edge_c.toFixed(0)} °C`;
    const work = (g.load_pct !== undefined ? `load ${g.load_pct} % · ` : '') + (g.power_w ? `${Math.round(g.power_w)} W · ` : '');
    $('gfan-' + i).textContent = work + (g.fan_rpm ? `${g.fan_rpm} RPM · ${g.fan_pct} %` : g.fan_pct ? `fan ${g.fan_pct} %` : 'fan stopped');
  });

  if ($('sensorBox').open) renderSensors();
  if ($('sub-curves').classList.contains('active')) updateCurveNow();
  renderProgress();
  renderHeaders();
  placeCards();
}

// ---- temperatures: every reading, and the ones shown large on top
const cpuDrivers = ['k10temp', 'coretemp', 'zenpower'], gpuDrivers = ['amdgpu', 'nouveau', 'nvidia'];

// Each reading has a key that keeps its name and place between restarts.
function readings() {
  const out = [];
  const add = (key, fallback, from, temp, more = {}) => out.push({ key, name: alias(key, fallback), from, temp, ...more });
  const cpu = status.temps.filter(t => cpuDrivers.includes(t.driver));
  if (cpu.length) add('cpu', 'CPU', 'processor', Math.max(...cpu.map(t => t.temp_c)), { main: true });
  const vms = {};
  gpuList().forEach(g => { vms[g.vm] = Math.max(vms[g.vm] || 0, g.temp_edge_c); });
  Object.entries(vms).forEach(([vm, t]) => add('gpu:' + vm, `GPU · ${vm}`, vm, t, { main: true }));
  // The board's own reading: named as such, or the first one of an ITE chip.
  const board = status.temps.find(t => /systin|system|motherboard|mainboard|ambient/i.test(t.label))
    || status.temps.find(t => /^it8/.test(t.driver) && /:temp1$/.test(t.id));
  status.temps.forEach(t => {
    const gpu = gpuDrivers.includes(t.driver), system = t === board;
    add('host:' + t.id, system ? 'Board' : gpu ? 'GPU' : t.label, t.driver, t.temp_c, { id: t.id, main: system || (gpu && /edge|temp1$/i.test(t.label + t.id)) });
  });
  Object.values(status.vms || {}).forEach(vm => (vm.sensors || []).forEach(s =>
    add(`vm:${vm.vm_name}:${s.id}`, s.label || s.id, vm.vm_name, s.temp_c)));
  return out;
}

const pinnedKeys = all => cfg.ui_prefs.pinned_sensors || all.filter(r => r.main).map(r => r.key);

function renderTiles() {
  const all = readings(), keys = pinnedKeys(all);
  paint($('temps'), arranged('tile', keys, k => k).map(k => all.find(r => r.key === k)).filter(Boolean).map(r => html`<div class="tile" ${sortable('tile', r.key)}>${movers('tile', r.name)}
    <div class="tileHead"><span class="muted">${r.name}</span><span class="admin">
      <button class="ghost" data-act="rename" data-key="${r.key}" data-name="${r.name}" title="Rename" aria-label="Rename ${r.name}">✎</button>
      <button class="ghost" data-act="pin" data-key="${r.key}" title="Remove from top" aria-label="Remove ${r.name} from top">×</button></span></div>
    <b>${r.temp.toFixed(0)} °C</b></div>`).join('') + pressureTile());
}

function renderSensors() {
  const hidden = new Set(cfg.ui_prefs.hidden_sensors), all = readings(), keys = pinnedKeys(all);
  paint($('sensors'), all.filter(r => !r.id || $('showHidden').checked || !hidden.has(r.id) || keys.includes(r.key)).map(r => html`<div style="opacity:${hidden.has(r.id) ? .5 : 1}">
    <span>${r.name} <span class="muted">${r.from}</span></span>
    <span class="row"><b>${r.temp.toFixed(1)} °C</b>
      <button class="ghost admin" data-act="pin" data-key="${r.key}">${keys.includes(r.key) ? 'Remove from top' : 'Show on top'}</button>
      <button class="ghost admin" data-act="rename" data-key="${r.key}" data-name="${r.name}">Rename</button>
      ${r.id ? html`<button class="ghost admin" data-act="hide" data-id="${r.id}">${hidden.has(r.id) ? 'Show' : 'Hide'}</button>` : ''}</span></div>`).join(''));
}

actions.pin = b => {
  const keys = [...pinnedKeys(readings())], i = keys.indexOf(b.dataset.key);
  if (i < 0) keys.push(b.dataset.key);
  else keys.splice(i, 1);
  cfg.ui_prefs.pinned_sensors = keys;
  markDirty();
  renderTiles();
  renderSensors();
};
actions.defaultTiles = () => {
  cfg.ui_prefs.pinned_sensors = null;
  markDirty();
  renderTiles();
  renderSensors();
};

function renderProgress() {
  const c = status.calibrate, box = $('progress');
  if (box.dataset.wizard) return; // the setup wizard draws this box itself
  if (!c?.active) {
    box.hidden = true;
    return;
  }
  box.hidden = false;
  const fan = cfg.fans.find(f => f.id === c.fan_id);
  box.innerHTML = html`<div class="row between"><strong>Calibrating ${fan?.name || c.fan_id}</strong><button data-act="stopCalibrate" class="admin danger">Stop</button></div>
    <div class="bar"><i style="width:${c.progress_pct || 0}%"></i></div>
    <div class="muted">${c.current_pwm} % → ${c.current_rpm} RPM</div>`;
}

$('showHidden').addEventListener('change', renderSensors);
$('sensorBox').addEventListener('toggle', () => status && renderSensors());

document.addEventListener('toggle', e => {
  const id = e.target.dataset?.fanDetails;
  if (id) e.target.open ? openFans.add(id) : openFans.delete(id);
}, true);

// Edits stay local until "Save"; GPU control applies at once.
$('sections').addEventListener('change', e => {
  const { fan, key } = e.target.dataset;
  if (fan === undefined) return;
  const f = cfg.fans[+fan];
  f[key] = e.target.type === 'checkbox' ? e.target.checked : e.target.type === 'number' ? +e.target.value : e.target.value;
  if (key === 'position') {
    f.airflow = positions[f.position]?.way || '';
    f.slot = 0;
    renderOverview();
    updateLive();
  }
  if (key === 'kind') {
    Object.assign(f, { rpm_table: [], calibration: '', start_pwm: 0, stop_pwm: 0, eff_min_pwm: 0, eff_max_pwm: 100 });
    if (f.kind === 'pump' || f.kind === 'cpu') f.min_pwm = Math.max(f.min_pwm || 0, 35);
  }
  markDirty();
  if (key === 'kind' || key === 'mode') renderOverview(), updateLive();
});

// Card settings apply at once, its own curve included.
function saveGPU(g, change) {
  cfg.gpu_controls ||= [];
  let c = cfg.gpu_controls.find(x => x.id === g.key);
  if (!c) cfg.gpu_controls.push(c = { id: g.key, name: g.name, mode: 'auto', fixed_pwm: 50, curve_id: '', min_pwm: 0, max_pwm: 100 });
  const curve = change(c);
  attempt(async () => {
    const saved = await api('/api/v1/gpus/control', curve ? { ...c, curve } : c);
    Object.assign(c, saved);
    if (curve) cfg.curves = (await api('/api/v1/config')).curves;
    gpuKeys = '';
    updateLive();
  }, 'Applied');
}

const gpuCurve = g => cfg.curves.find(x => x.id === `gpu-${g.key}`);
const startCurve = (g, from) => ({ ...(from ? structuredClone(from) : newCurveFor()), sources: [{ source: `vm:${g.vm}`, sensor_id: 'gpu_edge' }] });

$('sections').addEventListener('change', e => {
  const { gpu, key, point, source, sensor } = e.target.dataset;
  if (gpu === undefined) return;
  const g = gpuList()[+gpu], value = e.target.type === 'number' ? +e.target.value : e.target.value;
  saveGPU(g, c => {
    // Picking "Its own", or following a curve for the first time.
    if (key === 'curve_id' && value === 'own') return gpuCurve(g) || startCurve(g, cfg.curves.find(x => x.id === c.curve_id));
    if (key === 'mode' && value === 'curve' && !c.curve_id) { c.mode = value; return gpuCurve(g) || startCurve(g); }
    if (source === undefined && point === undefined && !responseKeys.includes(key)) { c[key] = value; return null; }
    const curve = structuredClone(gpuCurve(g));
    if (source !== undefined) {
      curve.sources = curve.sources.filter(s => !(s.source === source && (s.sensor_id || '') === sensor));
      if (e.target.checked) curve.sources.push({ source, sensor_id: sensor });
    } else if (point !== undefined) {
      const moved = curve.points[+point];
      moved[key] = Math.min(100, Math.max(key === 'temp_c' ? 20 : 0, Math.round(+e.target.value || 0)));
      settle(curve.points, moved);
    }
    else setResponse(curve, key, e.target.value);
    return curve;
  });
});

actions.addGpuPoint = b => {
  const g = gpuList()[+b.dataset.gpu];
  saveGPU(g, () => {
    const curve = structuredClone(gpuCurve(g)), last = curve.points.at(-1) || { temp_c: 40, pwm: 30 };
    curve.points.push({ temp_c: Math.min(100, last.temp_c + 5), pwm: Math.min(100, last.pwm) });
    return curve;
  });
};
actions.insertGpuPoint = b => {
  const g = gpuList()[+b.dataset.gpu];
  saveGPU(g, () => {
    const curve = structuredClone(gpuCurve(g));
    insertPoint(curve.points, +b.dataset.point);
    return curve;
  });
};
actions.removeGpuPoint = b => {
  const g = gpuList()[+b.dataset.gpu];
  if (gpuCurve(g).points.length < 2) return toast('A curve needs at least one point', true);
  saveGPU(g, () => {
    const curve = structuredClone(gpuCurve(g));
    curve.points.splice(+b.dataset.point, 1);
    return curve;
  });
};

actions.calibrate = b => {
  const fan = cfg.fans.find(f => f.id === b.dataset.id);
  const what = fan.kind === 'pump' ? 'The pump is measured from 30 to 100 % and never stopped.' : 'The fan is measured from full speed down to stopped.';
  if (dirty) return toast('Save or discard your changes first', true);
  if (confirm(`Calibrate ${fan.name}? ${what} It takes a few minutes.`)) {
    attempt(async () => { await api('/api/v1/fans/calibrate', { fan_id: fan.id }); await tick(); });
  }
};
// Spins one fan up so it can be found inside the case.
actions.findFan = b => {
  const fan = cfg.fans[+b.dataset.i], id = status.identify;
  const stop = id && id.driver === fan.driver && id.device_path === fan.device_path && id.pwm_channel === fan.pwm_channel;
  attempt(async () => {
    await api('/api/v1/fans/identify', stop ? { stop: true } : { driver: fan.driver, device_path: fan.device_path, pwm_channel: fan.pwm_channel, test_pwm: 100, duration_s: 15 });
    await tick();
  });
};
actions.stopCalibrate = () => attempt(() => api('/api/v1/fans/calibrate', { stop: true }));
actions.removeFan = b => {
  if (!confirm(`Remove ${cfg.fans[+b.dataset.i].name}? It returns to BIOS control when you save.`)) return;
  cfg.fans.splice(+b.dataset.i, 1);
  markDirty();
  renderOverview();
  updateLive();
};
actions.rename = b => {
  const name = prompt('Name for this sensor (empty to reset):', b.dataset.name);
  if (name === null) return;
  if (name.trim()) cfg.ui_prefs.sensor_aliases[b.dataset.key] = name.trim();
  else delete cfg.ui_prefs.sensor_aliases[b.dataset.key];
  markDirty();
  renderTiles();
  renderSensors();
};
actions.hide = b => {
  const list = cfg.ui_prefs.hidden_sensors, i = list.indexOf(b.dataset.id);
  if (i < 0) list.push(b.dataset.id);
  else list.splice(i, 1);
  markDirty();
  renderSensors();
};
