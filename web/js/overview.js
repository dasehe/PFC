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

function fanCard(f, i) {
  const field = (label, key, attrs = html`type="number" min="0" max="100"`) =>
    html`<label>${label}</label><input data-fan="${i}" data-key="${key}" ${attrs} value="${f[key] ?? 0}" />`;
  return html`<div class="card">
    <div class="row between"><h2>${f.name}</h2><span class="tag">${f.kind === 'pump' ? 'AIO pump' : 'Fan'}${f.enabled ? '' : ' · off'}</span></div>
    <div class="row between"><span class="big" id="rpm-${i}">–</span><span id="pwm-${i}" class="muted"></span></div>
    <div class="bar"><i id="bar-${i}"></i></div>
    <div class="muted" id="src-${i}"></div>
    <div class="error" id="err-${i}"></div>
    <div id="live-${i}"></div>
    <div class="muted">${f.calibration || 'Not calibrated yet'}</div>
    <details class="admin" data-fan-details="${f.id}" ${openFans.has(f.id) ? 'open' : ''}>
      <summary>Settings</summary>
      ${f.rpm_table?.length > 1 ? html`<div class="muted">Measured speed (RPM) at each power</div><div data-cal="${i}"></div>` : ''}
      <div class="pair">
        <label>Name</label><input data-fan="${i}" data-key="name" value="${f.name}" />
        <label>Type</label><select data-fan="${i}" data-key="kind">${option('fan', 'Fan', f.kind || 'fan')}${option('pump', 'AIO pump, never stops', f.kind)}</select>
        <label>Control</label><select data-fan="${i}" data-key="mode">${option('curve', 'Follow a curve', f.mode || 'curve')}${option('manual', 'Fixed speed', f.mode)}</select>
        ${f.mode === 'manual' ? field('Speed %', 'manual_pwm')
          : html`<label>Curve</label><select data-fan="${i}" data-key="curve_id">${cfg.curves.map(c => option(c.id, c.name, f.curve_id))}</select>`}
        ${field('Minimum %', 'min_pwm')}${field('Maximum %', 'max_pwm')}
        ${field('Starts at %', 'start_pwm')}${field('Stops below %', 'stop_pwm')}
        <label>Enabled</label><input type="checkbox" data-fan="${i}" data-key="enabled" ${f.enabled ? 'checked' : ''} />
      </div>
      <div class="row wrap">
        <button data-act="calibrate" data-id="${f.id}">Calibrate</button>
        <button data-act="removeFan" data-i="${i}" class="danger">Remove</button>
      </div>
    </details>
  </div>`;
}

// What each behaviour is for; the figures are those of the presets (presets.go).
const behaviours = {
  quiet: 'Silence first, for everyday use. Fans stay at 20 % up to 50 °C, react calmly (15 s) and reach 100 % at 83 °C.',
  balanced: 'Noise and temperature in balance, recommended. 25 % up to 45 °C, reacts in 8 s, 100 % at 82 °C.',
  performance: 'Cooling first, for long heavy loads; louder. At least 40 %, reacts in 3 s, 100 % already at 75 °C.',
  custom: 'Your own curves: each fan follows the one you choose. Use Edit curves to change them.',
};

// ---- live speed of every fan
let liveRange = localStorage.getItem('pfc.liveRange') || '1m', liveSamples = [];
const liveSeconds = { '10s': 10, '30s': 30, '1m': 60, '5m': 300 };
if (!liveSeconds[liveRange]) liveRange = '1m';

function drawFanCharts() {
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
    drawChart(box, [{ name: fan.name, color: 'var(--accent)', points }], { x0: end - span, x1: end, height: 96, unit: ' RPM',
      label: t => new Date(t * 1000).toLocaleTimeString(), when: t => t === end ? 'now' : t === end - span ? `−${range}` : '' });
  });
}

async function loadFanCharts() {
  if (!cfg?.fans.length || !$('login').hidden || document.hidden || !$('tab-overview').classList.contains('active')) return;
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
$('fans').addEventListener('toggle', e => e.target.querySelectorAll?.('[data-cal]').forEach(drawCalibration), true);

function renderOverview() {
  $('fans').innerHTML = cfg.fans.length ? html`${cfg.fans.map(fanCard)}` : '<p class="muted">No fans configured.</p>';
  $('liveRanges').hidden = !cfg.fans.length;
  drawFanCharts();
  $('fans').querySelectorAll('details[open] [data-cal]').forEach(drawCalibration);
  $('setupBanner').hidden = cfg.fans.length > 0 || !isAdmin();
  $('biosBanner').hidden = cfg.mode !== 'bios';
  // In BIOS mode the motherboard decides: nothing here applies.
  $('fans').querySelectorAll('input, select, button').forEach(el => { el.disabled = cfg.mode === 'bios'; });
  gpuKeys = '';
}

function gpuList() {
  return Object.values(status.vms || {}).flatMap(vm => (vm.gpus || []).map(g => ({ ...g, vm: vm.vm_name, key: `vm:${vm.vm_name}:${g.id}` })));
}

function renderGPUs(gpus) {
  $('gpus').innerHTML = gpus.map((g, i) => {
    const c = (cfg.gpu_controls || []).find(x => x.id === g.key) || { mode: 'auto', fixed_pwm: 50 };
    const control = g.fan_control === false
      ? html`<p class="muted">Fan control not available: ${g.note || 'not supported'}. The driver manages it.</p>`
      : html`<div class="pair admin">
          <label>Fan control</label><select data-gpu="${i}" data-key="mode">${option('auto', 'Driver (automatic)', c.mode)}${option('fixed', 'Fixed speed', c.mode)}${option('curve', 'Follow a curve', c.mode)}</select>
          ${c.mode === 'fixed' ? html`<label>Speed %</label><input type="number" min="0" max="100" data-gpu="${i}" data-key="fixed_pwm" value="${c.fixed_pwm}" />` : ''}
          ${c.mode === 'curve' ? html`<label>Curve</label><select data-gpu="${i}" data-key="curve_id">${cfg.curves.map(x => option(x.id, x.name, c.curve_id))}</select>` : ''}
        </div>`;
    return html`<div class="card"><div class="row between"><h2>${g.name}</h2><span class="tag">${g.vm}</span></div>
      <div class="row between"><span class="big" id="gtemp-${i}"></span><span class="muted" id="gfan-${i}"></span></div>${control}</div>`;
  }).join('');
  $('gpus').querySelectorAll('input, select').forEach(el => { el.disabled = cfg.mode === 'bios'; });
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
  if (pendingPreset) $('presetHelp').textContent += ' Press Save to apply.';
  $('editCurves').hidden = (pendingPreset || status.preset) !== 'custom' || status.mode === 'bios' || !cfg.fans.length;

  const gpus = gpuList();
  const cpu = Math.max(0, ...status.temps.filter(t => ['k10temp', 'coretemp', 'zenpower'].includes(t.driver)).map(t => t.temp_c));
  const tiles = (cpu ? [['CPU', cpu]] : []).concat(gpus.map(g => [`GPU · ${g.vm}`, g.temp_edge_c]));
  $('temps').innerHTML = tiles.map(([n, t]) => html`<div class="tile"><span class="muted">${n}</span><b>${t.toFixed(0)} °C</b></div>`).join('');

  cfg.fans.forEach((fan, i) => {
    const f = status.fans.find(x => x.id === fan.id);
    if (!f || !$('rpm-' + i)) return;
    $('rpm-' + i).textContent = `${f.rpm} RPM`;
    $('pwm-' + i).textContent = status.mode === 'bios' ? 'BIOS' : `${f.target_pwm} %`;
    $('bar-' + i).style.width = (status.mode === 'bios' ? 0 : f.target_pwm) + '%';
    $('src-' + i).textContent = typeof f.source_temp_c === 'number' ? `${f.source_temp_c.toFixed(0)} °C · ${f.source_label || ''}` : (f.source_label || '');
    $('err-' + i).textContent = f.last_error || '';
  });

  $('gpuSection').hidden = !gpus.length;
  const keys = gpus.map(g => g.key + g.fan_control).join();
  if (keys !== gpuKeys) {
    gpuKeys = keys;
    renderGPUs(gpus);
  }
  gpus.forEach((g, i) => {
    $('gtemp-' + i).textContent = `${g.temp_edge_c.toFixed(0)} °C`;
    $('gfan-' + i).textContent = g.fan_rpm ? `${g.fan_rpm} RPM · ${g.fan_pct} %` : g.fan_pct ? `fan ${g.fan_pct} %` : 'fan stopped';
  });

  if ($('sensorBox').open) renderSensors();
  renderProgress();
  renderHeaders();
}

function renderSensors() {
  const hidden = new Set(cfg.ui_prefs.hidden_sensors);
  const host = status.temps.filter(t => $('showHidden').checked || !hidden.has(t.id))
    .map(t => ({ key: 'host:' + t.id, id: t.id, name: alias('host:' + t.id, t.label), from: t.driver, temp: t.temp_c, hidden: hidden.has(t.id) }));
  const guests = Object.values(status.vms || {}).flatMap(vm => (vm.sensors || []).map(s => ({
    key: `vm:${vm.vm_name}:${s.id}`, name: alias(`vm:${vm.vm_name}:${s.id}`, s.label || s.id), from: vm.vm_name, temp: s.temp_c })));
  $('sensors').innerHTML = host.concat(guests).map(s => html`<div style="opacity:${s.hidden ? .5 : 1}">
    <span>${s.name} <span class="muted">${s.from}</span></span>
    <span class="row"><b>${s.temp.toFixed(1)} °C</b>
      <button class="ghost admin" data-act="rename" data-key="${s.key}" data-name="${s.name}">Rename</button>
      ${s.id ? html`<button class="ghost admin" data-act="hide" data-id="${s.id}">${s.hidden ? 'Show' : 'Hide'}</button>` : ''}</span></div>`).join('');
}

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
$('fans').addEventListener('change', e => {
  const { fan, key } = e.target.dataset;
  if (fan === undefined) return;
  const f = cfg.fans[+fan];
  f[key] = e.target.type === 'checkbox' ? e.target.checked : e.target.type === 'number' ? +e.target.value : e.target.value;
  if (key === 'kind') {
    Object.assign(f, { rpm_table: [], calibration: '', start_pwm: 0, stop_pwm: 0, eff_min_pwm: 0, eff_max_pwm: 100 });
    if (f.kind === 'pump') f.min_pwm = Math.max(f.min_pwm || 0, 35);
  }
  markDirty();
  if (key === 'kind' || key === 'mode') renderOverview(), updateLive();
});

$('gpus').addEventListener('change', e => {
  const { gpu, key } = e.target.dataset;
  if (gpu === undefined) return;
  const g = gpuList()[+gpu];
  cfg.gpu_controls ||= [];
  let c = cfg.gpu_controls.find(x => x.id === g.key);
  if (!c) cfg.gpu_controls.push(c = { id: g.key, name: g.name, mode: 'auto', fixed_pwm: 50, curve_id: cfg.curves[0]?.id || '', min_pwm: 0, max_pwm: 100 });
  c[key] = e.target.type === 'number' ? +e.target.value : e.target.value;
  attempt(async () => { await api('/api/v1/gpus/control', c); gpuKeys = ''; updateLive(); }, 'Applied');
});

actions.calibrate = b => {
  const fan = cfg.fans.find(f => f.id === b.dataset.id);
  const what = fan.kind === 'pump' ? 'The pump is measured from 30 to 100 % and never stopped.' : 'The fan is measured from full speed down to stopped.';
  if (dirty) return toast('Save or discard your changes first', true);
  if (confirm(`Calibrate ${fan.name}? ${what} It takes a few minutes.`)) {
    attempt(async () => { await api('/api/v1/fans/calibrate', { fan_id: fan.id }); await tick(); });
  }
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
  renderSensors();
};
actions.hide = b => {
  const list = cfg.ui_prefs.hidden_sensors, i = list.indexOf(b.dataset.id);
  if (i < 0) list.push(b.dataset.id);
  else list.splice(i, 1);
  markDirty();
  renderSensors();
};
