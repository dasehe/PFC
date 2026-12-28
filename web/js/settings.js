// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Settings: hardware setup, curves, machines, notifications, access, network, backup.
let curveId = '', drag = -1, wizardTimer = null;

const curve = () => cfg.curves.find(c => c.id === curveId);

// The temperature a curve reads right now, worked out as the server does.
function sourceTemps(source, sensor) {
  if (source === 'host') return status.temps.filter(t => t.id === sensor).map(t => t.temp_c);
  if (source === 'gpus') return gpuList().map(g => g.temp_edge_c).filter(t => t > 0);
  return (Object.values(status.vms || {}).find(v => 'vm:' + v.vm_name === source)?.sensors || []).filter(s => s.id === sensor).map(s => s.temp_c);
}

function powerAt(points, t) {
  const p = [...points].sort((a, b) => a.temp_c - b.temp_c);
  if (!p.length) return 0;
  if (t <= p[0].temp_c) return p[0].pwm;
  const i = p.findIndex(x => t <= x.temp_c);
  if (i < 0) return p.at(-1).pwm;
  const a = p[i - 1], b = p[i];
  return a.pwm + (b.pwm - a.pwm) * (t - a.temp_c) / (b.temp_c - a.temp_c || 1);
}

function updateCurveNow() {
  const c = curve();
  if (!c || !status) return;
  const values = c.sources.flatMap(s => sourceTemps(s.source, s.sensor_id));
  document.querySelectorAll('#curveForm [data-temp]').forEach(el => {
    const found = sourceTemps(el.dataset.temp, el.dataset.sensor);
    el.textContent = found.length ? `${Math.max(...found).toFixed(1)} °C` : '—';
  });
  $('curveSvg').querySelector('.now')?.remove();
  if (!values.length) return ($('curveNow').textContent = 'No temperature is being read: tick a source.');
  const avg = c.combine_mode === 'avg';
  const t = avg ? values.reduce((a, b) => a + b, 0) / values.length : Math.max(...values);
  const how = values.length < 2 ? '' : ` (${avg ? 'average' : 'hottest'} of ${values.map(v => v.toFixed(0)).join(', ')})`;
  $('curveNow').textContent = `Now: ${t.toFixed(1)} °C${how} → ${Math.round(powerAt(c.points, t))} %` + (c.response_s > 1 ? `. Fans follow it averaged over ${c.response_s} s.` : '');
  const x = X(Math.min(100, Math.max(20, t)));
  $('curveSvg').insertAdjacentHTML('beforeend', `<g class="now"><line x1="${x}" x2="${x}" y1="${Y(100)}" y2="${Y(0)}" stroke="var(--hot)" stroke-dasharray="4 3"/><circle cx="${x}" cy="${Y(powerAt(c.points, t))}" r="4"/></g>`);
}
const lines = id => $(id).value.split('\n').map(s => s.trim().replace(/\/+$/, '')).filter(Boolean);

// ---- setup wizard and drivers
const setupButtons = busy => document.querySelectorAll('[data-act=openAIO]').forEach(b => { b.disabled = busy; });
actions.goSetup = () => { showTab('settings'); showSub('cooling'); renderHeaders(); };

function watchWizard() {
  $('progress').dataset.wizard = '1';
  $('aioReport').hidden = true;
  setupButtons(true);
  clearInterval(wizardTimer);
  wizardTimer = setInterval(() => pollWizard().catch(() => {}), 1500);
}

async function startWizard(options) {
  // Installing packages as root is refused while admin/admin works; the installer already did it.
  await api('/api/v1/autosetup/start', { install_drivers: !auth.default_password, calibrate: true, ...options });
  showTab('overview');
  watchWizard();
}

actions.factoryReset = () => {
  const word = prompt('This deletes users, fans, curves, profiles, virtual machines, tokens and history. The login returns to admin / admin and virtual machines must be installed again.\n\nType RESET to confirm:');
  if (word === null) return;
  attempt(async () => {
    await api('/api/v1/factory-reset', { confirm: word.trim() });
    localStorage.clear();
    location.reload();
  });
};

// ---- all-in-one: everything from scratch in one go
actions.openAIO = () => {
  if (dirty || pendingPreset) return toast('Save or discard your changes first', true);
  $('aioHelp').textContent = behaviours[$('aioPreset').value];
  $('aioWarn').hidden = !cfg.fans.length;
  $('aioStart').textContent = cfg.fans.length ? 'Overwrite and start' : 'Start';
  showDriverWarning();
  $('aio').hidden = false;
  attempt(listConnectors);
};

// ---- what each connector cools, asked before anything is measured
let biosBeforeSpin = false;
const connectorRef = f => `${f.driver}-pwm${f.pwm_channel}`;

async function listConnectors() {
  $('aioForm').reset();
  $('aioHelp').textContent = behaviours[$('aioPreset').value];
  hw = await api('/api/v1/hardware');
  const known = f => cfg.fans.find(c => c.driver === f.driver && c.device_path === f.device_path && c.pwm_channel === f.pwm_channel);
  if (cfg.fans.length) $('aioForm').aioLiquid.value = cfg.fans.some(c => c.kind === 'pump') ? 'yes' : 'no';
  $('aioHeaders').innerHTML = hw.fans.map((f, i) => ({ f, i, fan: known(f) })).filter(x => x.f.pwm_channel > 0 && !['nouveau', 'amdgpu'].includes(x.f.driver)).map(({ f, i, fan }) => html`<div>
    <span>${fan?.name || f.label || `Connector ${f.pwm_channel}`} <span class="muted">${f.rpm} RPM</span></span>
    <span class="row"><button type="button" data-act="spin" data-i="${i}">Spin</button>
    <select data-ref="${connectorRef(f)}">${option('fan', 'Chassis or other', fan?.kind || 'fan')}${option('cpu', 'CPU cooler', fan?.kind)}${option('pump', 'AIO pump', fan?.kind)}</select></span></div>`).join('');
}

actions.spin = b => attempt(async () => {
  const f = hw.fans[+b.dataset.i];
  if (cfg.mode === 'bios') { // nothing can be driven while the motherboard is in control
    biosBeforeSpin = true;
    await api('/api/v1/mode', { mode: 'auto' });
    cfg.mode = status.mode = 'auto';
  }
  await api('/api/v1/fans/identify', { driver: f.driver, device_path: f.device_path, pwm_channel: f.pwm_channel, test_pwm: 100, duration_s: 15 });
  b.textContent = 'Spinning…';
  setTimeout(() => { b.textContent = 'Spin'; }, 15000);
});

const stopSpinning = () => api('/api/v1/fans/identify', { stop: true });
$('aioPreset').addEventListener('change', e => { $('aioHelp').textContent = behaviours[e.target.value]; });

// Calibrating a behaviour measures the fans again and adapts it to this
// machine; for Custom it only measures, your curves and limits stay.
actions.calibrateProfile = b => {
  if (dirty) return toast('Save or discard your changes first', true);
  const name = b.dataset.name || pendingPreset || status.preset;
  const custom = name === 'custom';
  const what = custom ? 'measured values of every fan (your curves and limits stay)' : `measured values of every fan and adjusts ${title(name)} to this machine`;
  if (!confirm(`This takes a few minutes per fan and overwrites the ${what}. Continue?`)) return;
  attempt(async () => {
    if (custom && status.preset !== 'custom') await api('/api/v1/preset', { name });
    await startWizard({ recalibrate: true, preset: custom ? '' : name });
    await load();
  });
};
actions.useProfile = b => attempt(async () => {
  if (dirty) return toast('Save or discard your changes first', true);
  await api('/api/v1/preset', { name: b.dataset.name });
  await load();
}, 'Applied');
// Said wherever drivers could be installed, while the default password blocks it.
function showDriverWarning() {
  document.querySelectorAll('.driverWarn').forEach(p => { p.hidden = !auth?.default_password; });
}
actions.changePassword = () => { $('aio').hidden = true; actions.account(); };

actions.closeAIO = () => attempt(async () => {
  $('aio').hidden = true;
  await stopSpinning();
  if (biosBeforeSpin) await api('/api/v1/mode', { mode: 'bios' });
  biosBeforeSpin = false;
  await load();
});
actions.closeReport = () => { $('aioReport').hidden = true; };
actions.stopWizard = () => attempt(() => api('/api/v1/autosetup/stop', {}));
$('aioForm').addEventListener('submit', e => {
  e.preventDefault();
  const chosen = kind => [...$('aioHeaders').querySelectorAll('select')].filter(s => s.value === kind).map(s => s.dataset.ref);
  const liquid = $('aioForm').aioLiquid.value === 'yes';
  if (liquid && !chosen('pump').length) return toast('Say which connector is the pump: use Spin to find it', true);
  if (!liquid && chosen('pump').length) return toast('You said there is no liquid cooling, but one connector is marked as pump', true);
  $('aio').hidden = true;
  biosBeforeSpin = false;
  attempt(async () => {
    await stopSpinning();
    await startWizard({ recalibrate: true, reset_limits: true, preset: $('aioPreset').value, declared: true, pumps: chosen('pump'), cpu_fans: chosen('cpu') });
  });
});

async function pollWizard() {
  const st = await api('/api/v1/autosetup/status');
  const box = $('progress');
  box.hidden = false;
  const c = status.calibrate;
  const detail = st.active && c?.active ? html`<div class="muted">${c.current_pwm} % → ${c.current_rpm} RPM</div>` : '';
  box.innerHTML = html`<div class="row between"><strong>${st.message || 'Working…'}</strong><button data-act="stopWizard" class="danger">Stop</button></div>
    <div class="bar"><i style="width:${st.progress_pct || 0}%"></i></div>${detail}`;
  if (!st.active && st.done) {
    clearInterval(wizardTimer);
    delete box.dataset.wizard;
    box.hidden = true;
    setupButtons(false);
    await load();
    showReport(st);
    toast(st.error || st.message, !!st.error);
  }
}

function showReport(st) {
  const results = st.results || [];
  if (!results.length) return;
  $('aioReport').innerHTML = html`<div class="row between"><h2>${st.stopped ? 'Setup stopped' : 'Setup finished'}</h2><button data-act="closeReport">Close</button></div>
    <div class="list">${results.map(r => html`<div><span><b>${r.name}</b> <span class="muted">${kindName(r.kind)}</span></span><span class="${r.ok ? 'muted' : 'error'}">${r.detail}</span></div>`)}</div>`;
  $('aioReport').hidden = false;
}

// A wizard started before this page was loaded is followed too.
async function resumeWizard() {
  if (!isAdmin()) return;
  if ((await api('/api/v1/autosetup/status')).active) watchWizard();
  if ((await api('/api/v1/loadtest')).active) watchLoadTest();
  watchInfluence();
}

actions.diagnose = () => attempt(async () => {
  $('diagnosis').textContent = 'Checking…';
  const d = await api('/api/v1/autosetup/diagnose');
  $('diagnosis').innerHTML = html`<p>${d.board_vendor || ''} ${d.board_name || ''} · kernel ${d.kernel || '?'} · ${d.temp_count} temperatures · ${d.pwm_count} fan headers</p><p>${d.summary}</p>${
    (d.actions || []).map(a => html`<div class="row between"><span><b>${a.title}</b> ${a.description}</span><button data-act="driver" data-id="${a.id}">Install</button></div>`)}`;
});
actions.driver = b => {
  if (!confirm('Install this on the server? It may add packages and load a kernel module.')) return;
  b.disabled = true;
  attempt(async () => {
    await api('/api/v1/autosetup/install-driver', { action_id: b.dataset.id });
    await load();
    actions.diagnose();
  }, 'Installed');
};

// ---- headers not yet in use
function renderHeaders() {
  if (!$('sub-cooling').classList.contains('active') || !hw) return;
  const used = f => cfg.fans.some(c => c.driver === f.driver && c.device_path === f.device_path && c.pwm_channel === f.pwm_channel);
  const free = hw.fans.filter(f => f.pwm_channel > 0 && !used(f));
  const id = status.identify;
  $('headers').innerHTML = free.map(f => {
    const running = id && id.driver === f.driver && id.device_path === f.device_path && id.pwm_channel === f.pwm_channel;
    const i = hw.fans.indexOf(f);
    return html`<div><span>${f.driver} · header ${f.pwm_channel} <span class="muted">${running ? id.current_rpm : f.rpm} RPM${running ? ' · testing' : ''}</span></span>
      <span class="row"><button data-act="identify" data-i="${i}">Test</button><button data-act="addFan" data-i="${i}">Add</button></span></div>`;
  }).join('') || '<div class="muted">Every header with a fan is in use.</div>';
}

actions.identify = b => {
  const f = hw.fans[+b.dataset.i];
  attempt(() => api('/api/v1/fans/identify', { driver: f.driver, device_path: f.device_path, pwm_channel: f.pwm_channel, test_pwm: 100, duration_s: 8 }));
};
actions.addFan = b => {
  const f = hw.fans[+b.dataset.i];
  cfg.fans.push({
    id: `${f.driver}-pwm${f.pwm_channel}`, name: f.label || `Fan ${f.pwm_channel}`, driver: f.driver, device_path: f.device_path,
    pwm_channel: f.pwm_channel, fan_channel: f.fan_channel, mode: 'curve', kind: 'fan', min_pwm: 20, max_pwm: 100,
    manual_pwm: 50, curve_id: cfg.curves[0]?.id || '', enabled: true,
  });
  markDirty();
  renderOverview();
  updateLive();
  renderHeaders();
};

// ---- curve editor
const X = t => 34 + (t - 20) / 80 * 456, Y = p => 275 - p / 100 * 262;
const T = x => Math.round(Math.min(100, Math.max(20, 20 + (x - 34) / 456 * 80)));
const P = y => Math.round(Math.min(100, Math.max(0, (275 - y) / 262 * 100)));

// Curves made for a behaviour are shown, not edited.
function lockProfileCurve() {
  const locked = Boolean(curve()?.profile);
  $('curveForm').querySelectorAll('input, select').forEach(el => { el.disabled = locked; });
  $('curvePoints').querySelectorAll('input, button').forEach(el => { el.disabled = locked; });
  $('curveSvg').classList.toggle('locked', locked);
  $('curveLocked').hidden = !locked;
  $('loadTestBtn').disabled = locked;
  document.querySelector('[data-act=deleteCurve]').disabled = locked;
}

// ---- fit a curve by loading the processor
let loadTimer = null, loadBusy = false;

actions.loadTest = () => {
  const c = curve();
  const fans = cfg.fans.filter(f => f.curve_id === c.id && f.mode !== 'manual').map(f => f.id);
  if (!fans.length) return toast('Tick which fans follow this curve first', true);
  if (!confirm('Every processor core will be busy for about 5 minutes, which slows down your virtual machines meanwhile. Continue?')) return;
  attempt(async () => {
    await api('/api/v1/loadtest', { curve: c, fans });
    watchLoadTest();
  });
};
actions.stopLoadTest = () => attempt(() => api('/api/v1/loadtest', { stop: true }));

function watchLoadTest() {
  clearInterval(loadTimer);
  loadTimer = setInterval(() => pollLoadTest().catch(() => {}), 1500);
  pollLoadTest().catch(() => {});
}

async function pollLoadTest() {
  const t = await api('/api/v1/loadtest');
  loadBusy = t.active;
  document.querySelectorAll('#headers [data-act=identify]').forEach(b => { b.disabled = t.active; });
  $('loadTest').hidden = !t.active;
  $('loadTestBtn').disabled = t.active || Boolean(curve()?.profile);
  if (t.active) {
    const what = { rest: 'Reading the temperature at rest', load: 'Processor busy, fans at medium speed' }[t.phase] || 'Processor busy, fans at full speed';
    $('loadTest').innerHTML = html`<div class="row between"><span>${what}: <b>${(t.temp_c || 0).toFixed(1)} °C</b></span><button data-act="stopLoadTest" class="danger">Stop</button></div><div class="bar"><i style="width:${t.progress_pct || 0}%"></i></div>`;
    return;
  }
  clearInterval(loadTimer);
  if (t.error) return toast(t.error, true);
  const c = cfg.curves.find(x => x.id === t.curve_id);
  if (!t.points || !c) return;
  c.points = t.points;
  curveId = c.id;
  renderCooling();
  markDirty();
  $('loadTest').hidden = false;
  $('loadTest').innerHTML = html`<p>Rest ${t.rest_c.toFixed(0)} °C, under load ${t.medium_c.toFixed(0)} °C, at full speed ${t.full_c.toFixed(0)} °C. The new points are on the chart: check them and press <b>Save</b>.</p>${t.note ? html`<p class="warnText">${t.note}</p>` : ''}`;
}

// ---- which fan helps which temperature
let influenceTimer = null;

actions.influence = () => {
  if (dirty) return toast('Save or discard your changes first', true);
  const load = $('influenceLoad').checked;
  if (!confirm(`This takes about ${3 + cfg.fans.length * 4} minutes and changes the fan speeds.${load ? ' Every processor core will be busy, which slows down your virtual machines.' : ' Run your game or program now and keep it running.'} Continue?`)) return;
  attempt(async () => { await api('/api/v1/influence', { cpu_load: load }); watchInfluence(); });
};
actions.stopInfluence = () => attempt(() => api('/api/v1/influence', { stop: true }));

function watchInfluence() {
  clearInterval(influenceTimer);
  influenceTimer = setInterval(() => pollInfluence().catch(() => {}), 2000);
  pollInfluence().catch(() => {});
}

async function pollInfluence() {
  const x = await api('/api/v1/influence');
  $('influenceBtn').disabled = x.active;
  loadBusy = x.active;
  const temps = t => Object.entries(t || {}).map(([n, v]) => `${n} ${v.toFixed(1)} °C`).join(' · ');
  if (x.active) {
    $('influence').innerHTML = html`<div class="row between"><span>${x.stage}: <b>${temps(x.temps)}</b></span><button data-act="stopInfluence" class="danger">Stop</button></div><div class="bar"><i style="width:${x.progress_pct || 0}%"></i></div>`;
    return;
  }
  clearInterval(influenceTimer);
  if (!x.done) return;
  const names = [...new Set((x.effects || []).flatMap(e => Object.keys(e.change)))].sort();
  const useless = (x.effects || []).filter(e => !e.helps).map(e => e.name);
  $('influence').innerHTML = html`${x.error ? html`<p class="warnText">${x.error}</p>` : ''}
    ${x.effects ? html`<table class="plain"><thead><tr><td>Impact at full power</td>${names.map(n => html`<td>${n}</td>`)}</tr></thead><tbody>${x.effects.map(e => html`<tr><td>${e.name}${e.helps ? ' ✓' : ''}</td>${names.map(n => html`<td>${e.change[n] > 0 ? '+' : ''}${e.change[n]} °C</td>`)}</tr>`)}</tbody></table>
    <p class="muted">Below 0 means it cools. Temperatures move by themselves about ${names.map(n => `${x.noise?.[n] ?? 0} °C (${n})`).join(', ')}; smaller differences are not told apart, and ✓ marks the fans that did help.</p>
    ${useless.length ? html`<p><b>No measurable help from ${useless.join(', ')}: they can stay slow and quiet.</b></p>` : ''}` : ''}`;
}

// ---- case airflow: a drawing of the case and what each choice would do
const goalText = {
  '': ['Leave it alone', 'Fans follow their curves only.'],
  dust: ['Less dust', 'A little more air in than out, so dust stays at the filtered intakes.'],
  balanced: ['Balanced flow', 'As much air in as out.'],
  cooling: ['Better thermal flow', 'As much in as out, and case fans never below 45 % so air keeps crossing the case. Louder.'],
};

function caseDiagram() {
  const at = { front: [262, 45], bottom: [105, 168], side: [105, 100], top: [105, 12], rear: [-60, 45] };
  const seen = {};
  const marks = cfg.fans.filter(f => at[f.position] && f.airflow).map(f => {
    const n = (seen[f.position] = (seen[f.position] || 0) + 1) - 1;
    let [x, y] = at[f.position];
    if (['front', 'rear'].includes(f.position)) y += n * 36;
    else x += n * 62;
    const into = f.airflow === 'intake';
    const arrow = { front: into ? '←' : '→', rear: into ? '→' : '←', top: into ? '↓' : '↑', bottom: into ? '↑' : '↓', side: into ? '⊙' : '⊗' }[f.position];
    return html`<g><text x="${x}" y="${y}" font-size="16" style="fill:${into ? 'var(--accent)' : 'var(--hot)'}">${arrow}${(f.fan_count || 1) > 1 ? ` ×${f.fan_count}` : ''}</text><text x="${x}" y="${y + 14}">${f.name.slice(0, ['front', 'rear'].includes(f.position) ? 22 : 12)}</text></g>`;
  });
  if (!marks.length) return '<p class="muted">Give each fan a position in its Settings (Overview) to draw the case.</p>';
  return String(html`<svg class="chart casebox" viewBox="-65 0 455 200"><rect x="55" y="28" width="195" height="125" rx="8" fill="none" stroke="var(--line)" stroke-width="2"/><text x="135" y="95">case</text><text x="262" y="20">front</text><text x="-60" y="20">rear</text>${marks}</svg><div class="legend muted"><span class="speed">● Air in</span><span class="temp">● Air out</span></div>`);
}

async function renderAirflow() {
  $('caseDiagram').innerHTML = caseDiagram();
  const { options } = await api('/api/v1/airflow');
  const word = { positive: 'positive', neutral: 'neutral', negative: 'negative' };
  $('airflowChoices').innerHTML = options.length ? html`${options.map(o => html`<label class="row choice"><input type="radio" name="airflowGoal" value="${o.goal}" ${(cfg.airflow_goal || '') === o.goal ? 'checked' : ''} />
    <span><b>${goalText[o.goal][0]}</b> <span class="muted">${goalText[o.goal][1]}</span><br><span class="muted">Now it would be: ${word[o.balance]} pressure · in ${o.in}, out ${o.out} RPM · intakes at ${o.intake_pct} %${o.short ? ' (not enough even at their limit)' : ''}</span></span></label>`)}`
    : '<p class="muted">Say which way each fan blows to compare the choices.</p>';
}

function renderCooling() {
  queueMicrotask(updateCurveNow);
  if (!curve()) curveId = (cfg.fans.map(f => cfg.curves.find(c => c.id === f.curve_id)).find(Boolean) || cfg.curves[0])?.id || '';
  const group = (label, list) => list.length ? html`<optgroup label="${label}">${list.map(c => option(c.id, c.name, curveId))}</optgroup>` : '';
  $('curveSelect').innerHTML = [group('Custom (yours)', cfg.curves.filter(c => !c.profile)), group('Made by the setup (read only)', cfg.curves.filter(c => c.profile))].join('');
  $('critical').value = cfg.critical_temp_c;
  renderAirflow();
  $('intakeLimit').value = cfg.intake_limit || 70;
  showDriverWarning();
  renderCurveChart();
  renderCurveForm();
  lockProfileCurve();
  renderHeaders();
}

function renderCurveChart() {
  const c = curve();
  if (!c) return ($('curveSvg').innerHTML = '');
  const grid = [];
  for (let p = 0; p <= 100; p += 25) grid.push(html`<line x1="34" x2="490" y1="${Y(p)}" y2="${Y(p)}" stroke="var(--line)"/><text x="4" y="${Y(p) + 4}" fill="var(--muted)" font-size="11">${p}%</text>`);
  for (let t = 20; t <= 100; t += 20) grid.push(html`<text x="${X(t)}" y="294" fill="var(--muted)" font-size="11" text-anchor="${t === 100 ? 'end' : 'middle'}">${t}°</text>`);
  const pts = [...c.points].sort((a, b) => a.temp_c - b.temp_c);
  const line = [`34,${Y(pts[0]?.pwm || 0)}`, ...pts.map(p => `${X(p.temp_c)},${Y(p.pwm)}`), `490,${Y(pts.at(-1)?.pwm || 0)}`].join(' ');
  // Points are numbered from the coldest up; the rows below use the same numbers.
  const order = c.points.map((_, i) => i).sort((a, b) => c.points[a].temp_c - c.points[b].temp_c);
  const number = i => order.indexOf(i) + 1;
  const circles = c.points.map((p, i) => html`<circle cx="${X(p.temp_c)}" cy="${Y(p.pwm)}" r="10" data-i="${i}"><title>Point ${number(i)}: ${p.temp_c} °C → ${p.pwm} %</title></circle><text class="point-no" x="${X(p.temp_c)}" y="${Y(p.pwm) + 4}">${number(i)}</text>`);
  $('curveSvg').innerHTML = html`${grid}<polyline fill="none" stroke="var(--accent)" stroke-width="2.5" points="${line}"/>${circles}`;
  const input = (i, key, value, min, max, name) => html`<input type="number" min="${min}" max="${max}" value="${value}" data-point="${i}" data-key="${key}" aria-label="${name} of point ${number(i)}" />`;
  $('curvePoints').innerHTML = order.map(i => html`<div class="point"><span class="point-badge">${number(i)}</span>
    ${input(i, 'temp_c', c.points[i].temp_c, 20, 100, 'Temperature')}<span>°C →</span>
    ${input(i, 'pwm', c.points[i].pwm, 0, 100, 'Power')}<span>%</span>
    <button class="ghost danger" data-act="removePoint" data-i="${i}" title="Remove point ${number(i)}">×</button></div>`).join('');
}

function renderCurveForm() {
  const c = curve();
  if (!c) return ($('curveForm').innerHTML = '');
  const has = (source, sensor) => c.sources.some(s => s.source === source && (!sensor || s.sensor_id === sensor));
  const box = (source, sensor, label) => html`<label class="row"><input type="checkbox" data-source="${source}" data-sensor="${sensor}" ${has(source, sensor) ? 'checked' : ''}/> ${label} <b data-temp="${source}" data-sensor="${sensor}"></b></label>`;
  const hidden = new Set(cfg.ui_prefs.hidden_sensors);
  const sources = [
    ...status.temps.filter(t => !hidden.has(t.id) || has('host', t.id)).map(t => box('host', t.id, html`${alias('host:' + t.id, t.label)} <span class="muted">${t.driver}</span>`)),
    box('gpus', '', 'Every virtual machine GPU'),
    ...Object.values(status.vms || {}).flatMap(vm => (vm.sensors || []).map(s => box('vm:' + vm.vm_name, s.id, html`${s.label || s.id} <span class="muted">${vm.vm_name}</span>`))),
  ];
  const num = (label, key, help) => html`<label data-help="${help}">${label}</label><input type="number" step="any" min="0" data-curve="${key}" value="${c[key] || 0}" />`;
  // A fan follows exactly one curve: ticking it here moves it to this one.
  const followers = cfg.fans.map((fan, i) => {
    const on = fan.curve_id === c.id && fan.mode !== 'manual';
    return html`<label class="row"><input type="checkbox" data-follow="${i}" ${on ? 'checked disabled' : ''}/> ${fan.name} <span class="muted">${on ? '' : fan.mode === 'manual' ? 'fixed speed' : cfg.curves.find(x => x.id === fan.curve_id)?.name || ''}</span></label>`;
  });
  $('curveForm').innerHTML = html`<h3 data-help="Each fan follows exactly one curve. Tick a fan to move it to this one.">Fans that follow this curve</h3><div>${followers.length ? followers : html`<span class="muted">No fans yet.</span>`}</div><div class="pair">
      <label data-help="Any name for this curve.">Name</label><input data-curve="name" value="${c.name}" />
      <label data-help="With more than one temperature ticked below: follow the hottest one or their average.">Several sensors</label><select data-curve="combine_mode">${option('max', 'Use the hottest', c.combine_mode)}${option('avg', 'Use the average', c.combine_mode)}</select>
      ${num('Response time (s)', 'response_s', 'Short temperature spikes are averaged over this time. Longer is calmer.')}
      ${num('Hysteresis (°C)', 'hysteresis_c', 'The temperature must drop this much before the fan slows down, so it does not keep changing.')}
      ${num('Speed up (% per s)', 'ramp_up_pct_per_s', '0 is immediate')}
      ${num('Slow down (% per s)', 'ramp_down_pct_per_s', '0 is immediate')}
    </div><h3 data-help="The temperatures this curve reacts to.">Temperature sources</h3><div style="max-height:220px;overflow:auto">${sources}</div>`;
}

function curveChanged(form) {
  queueMicrotask(updateCurveNow);
  markDirty();
  renderCurveChart();
  if (form) renderCurveForm();
}

$('curvePoints').addEventListener('change', e => {
  const { point, key } = e.target.dataset;
  if (point === undefined) return;
  const [low, high] = key === 'temp_c' ? [20, 100] : [0, 100];
  curve().points[+point][key] = Math.min(high, Math.max(low, Math.round(+e.target.value || 0)));
  curve().points.sort((a, b) => a.temp_c - b.temp_c);
  curveChanged(false);
});
$('curveSelect').addEventListener('change', e => { curveId = e.target.value; renderCurveChart(); renderCurveForm(); lockProfileCurve(); updateCurveNow(); });
$('curveForm').addEventListener('change', e => {
  const c = curve(), { curve: key, source, sensor, follow } = e.target.dataset;
  if (follow !== undefined) {
    Object.assign(cfg.fans[+follow], { curve_id: c.id, mode: 'curve' });
    renderOverview();
    updateLive();
    renderCurveForm();
  }
  if (key) c[key] = e.target.type === 'number' ? +e.target.value : e.target.value;
  if (source) {
    c.sources = c.sources.filter(s => !(s.source === source && (source === 'gpus' || s.sensor_id === sensor)));
    if (e.target.checked) c.sources.push({ source, sensor_id: sensor });
  }
  if (key === 'name') $('curveSelect').selectedOptions[0].textContent = c.name;
  curveChanged(false);
});

const svgPoint = e => {
  const r = $('curveSvg').getBoundingClientRect();
  return { x: (e.clientX - r.left) * 500 / r.width, y: (e.clientY - r.top) * 300 / r.height };
};
$('curveSvg').addEventListener('pointerdown', e => {
  if (!curve() || curve().profile) return;
  if (e.target.tagName === 'circle') {
    drag = +e.target.dataset.i;
    $('curveSvg').setPointerCapture(e.pointerId);
  } else {
    const { x, y } = svgPoint(e);
    curve().points.push({ temp_c: T(x), pwm: P(y) });
    curve().points.sort((a, b) => a.temp_c - b.temp_c);
    curveChanged(false);
  }
});
$('curveSvg').addEventListener('pointermove', e => {
  if (drag < 0) return;
  const { x, y } = svgPoint(e);
  curve().points[drag] = { temp_c: T(x), pwm: P(y) };
  curveChanged(false);
});
$('curveSvg').addEventListener('pointerup', () => {
  if (drag >= 0) curve().points.sort((a, b) => a.temp_c - b.temp_c);
  drag = -1;
});
$('curveSvg').addEventListener('dblclick', e => {
  if (e.target.tagName === 'circle' && !curve().profile) actions.removePoint(e.target);
});
actions.removePoint = el => {
  if (curve().points.length <= 1) return toast('A curve needs at least one point', true);
  curve().points.splice(+el.dataset.i, 1);
  curveChanged(false);
};

actions.editCurves = () => {
  showTab('settings');
  showSub('cooling');
  renderHeaders();
  $('curveSelect').closest('.card').scrollIntoView({ behavior: 'smooth' });
};

// A new curve is a copy of the one on screen, to be changed freely. The fans'
// measured values stay with each fan, whichever curve it follows.
actions.newCurve = () => {
  const name = prompt('Name of the new curve:');
  if (!name?.trim()) return;
  const from = curve() || { combine_mode: 'max', sources: [{ source: 'gpus', sensor_id: '' }], points: [{ temp_c: 40, pwm: 25 }, { temp_c: 80, pwm: 100 }], hysteresis_c: 3, ramp_up_pct_per_s: 10, ramp_down_pct_per_s: 3, response_s: 8 };
  curveId = 'curve-' + Date.now().toString(36);
  cfg.curves.push({ ...structuredClone(from), id: curveId, name: name.trim(), profile: undefined });
  renderCooling();
  markDirty();
};
actions.deleteCurve = () => {
  if (curve()?.profile) return toast('This curve belongs to a behaviour; the setup keeps it', true);
  if (cfg.fans.some(f => f.curve_id === curveId)) return toast('A fan uses this curve', true);
  if ((cfg.cooling_profiles || []).some(p => Object.values(p.fans).some(a => a.curve_id === curveId))) return toast('A saved profile uses this curve', true);
  if (!confirm(`Delete the curve ${curve()?.name}?`)) return;
  cfg.curves = cfg.curves.filter(c => c.id !== curveId);
  renderCooling();
  markDirty();
};
$('critical').addEventListener('change', e => { cfg.critical_temp_c = +e.target.value; markDirty(); });
$('airflowChoices').addEventListener('change', e => {
  if (e.target.name !== 'airflowGoal') return;
  cfg.airflow_goal = e.target.value;
  markDirty();
});
$('intakeLimit').addEventListener('change', e => { cfg.intake_limit = +e.target.value; markDirty(); });

// ---- virtual machines
function renderVMs() {
  const live = status.vms || {};
  const names = [...new Set([...(cfg.vms || []).map(v => v.name), ...Object.keys(live)])];
  $('vmList').innerHTML = names.map(name => {
    const v = (cfg.vms || []).find(x => x.name === name) || { name, enabled: true, os: live[name]?.os };
    return html`<div><span><b>${name}</b> <span class="muted">${v.os || ''} ${live[name] ? '· agent ' + (live[name].version || '') : '· not reporting'}</span></span>
      <span class="row"><label class="row"><input type="checkbox" data-vm="${name}" data-os="${v.os || ''}" ${v.enabled ? 'checked' : ''}/> Use its sensors</label>
      <button class="danger" data-act="removeVM" data-name="${name}">Remove</button></span></div>`;
  }).join('') || '<div class="muted">No machines yet.</div>';
}
$('vmList').addEventListener('change', e => {
  const { vm, os } = e.target.dataset;
  attempt(async () => { await api('/api/v1/vms', { name: vm, os, enabled: e.target.checked }); await load(); });
});
actions.removeVM = b => {
  if (confirm(`Remove ${b.dataset.name}? Its token stops working.`)) {
    attempt(async () => { await api('/api/v1/vms/' + encodeURIComponent(b.dataset.name), undefined, 'DELETE'); await load(); });
  }
};
actions.installer = () => attempt(async () => {
  const name = $('vmName').value.trim(), windows = $('vmOS').value === 'windows';
  if (!/^[A-Za-z0-9._-]+$/.test(name)) throw new Error('Use the VM name: letters, numbers, dots, dashes');
  const net = await api('/api/v1/server');
  let url = location.origin, token = '';
  if (net.tls_enabled) url = `https://${location.hostname}:${net.tls_addr.split(':').pop()}`;
  if (!auth.no_auth) token = (await api(`/api/v1/vms/${encodeURIComponent(name)}/token`, {})).token;
  // The installer that matches this server's version.
  const release = /^v(?!0\.0\.0)\d+\.\d+\.\d+(-[\w.]+)?$/.test(version) ? 'download/' + version : 'latest/download';
  const base = 'https://github.com/dasehe/PFC/releases/' + release;
  const fp = net.tls_enabled ? net.fingerprint : '';
  $('installer').textContent = windows
    ? `irm ${base}/install-agent.ps1 -OutFile $env:TEMP\\pfc-install.ps1; & $env:TEMP\\pfc-install.ps1 -ServerUrl "${url}" -VmName "${name}" ${token ? `-Token "${token}"` : '-NoAuth'}${fp ? ` -Fingerprint "${fp}"` : ''}`
    : `curl -fsSL ${base}/install-agent.sh | sudo bash -s -- --server ${url} --vm ${name}${token ? ` --token ${token}` : ''}${fp ? ` --fingerprint ${fp}` : ''}`;
  $('installer').hidden = false;
  toast(windows ? 'Run it in an administrator PowerShell on the guest' : 'Run it on the guest');
});

// ---- notifications
async function loadAlerts() {
  const a = await api('/api/v1/alerts');
  $('ntfyURL').value = a.settings?.ntfy_url || '';
  $('hookURL').value = a.settings?.webhook_url || '';
  $('alertMsg').textContent = a.last_error ? 'Last delivery failed: ' + a.last_error : '';
  $('events').innerHTML = a.events.map(e => html`<div><span>${e.message}</span><span class="muted">${new Date(e.time).toLocaleString()}</span></div>`).join('') || '<div class="muted">Nothing has happened.</div>';
}
actions.saveAlerts = () => attempt(() => api('/api/v1/alerts/settings', { ntfy_url: $('ntfyURL').value.trim(), webhook_url: $('hookURL').value.trim() }, 'PUT'), 'Saved');
actions.testAlerts = () => attempt(() => api('/api/v1/alerts/test', {}), 'Test sent');

// ---- access
async function loadAccess() {
  const [users, tokens, net, st] = await Promise.all([api('/api/v1/auth/users'), api('/api/v1/auth/tokens'), api('/api/v1/server'), api('/api/v1/auth/status')]);
  auth = { ...auth, ...st };
  $('users').innerHTML = users.map(u => html`<div><b>${u.username}</b><span class="row">
    <select data-user="${u.username}">${option('user', 'Viewer', u.role)}${option('admin', 'Administrator', u.role)}</select>
    <button data-act="resetPassword" data-name="${u.username}">Set password</button><button class="danger" data-act="removeUser" data-name="${u.username}">Remove</button></span></div>`).join('');
  $('tokens').innerHTML = tokens.map(t => html`<div><span>${t.name} <span class="muted">${t.role === 'admin' ? 'administrator' : 'read only'}</span></span><button class="danger" data-act="removeToken" data-name="${t.name}">Revoke</button></div>`).join('') || '<div class="muted">No tokens.</div>';
  $('guestOn').checked = st.guest_enabled;
  $('noAuth').checked = st.no_auth;
  $('perVM').checked = net.shared_agent_token_disabled;
}
const userPath = name => '/api/v1/auth/users/' + encodeURIComponent(name);
actions.addUser = () => attempt(async () => {
  await api('/api/v1/auth/users', { username: $('newUser').value, password: $('newPass').value, role: $('newRole').value });
  $('newUser').value = $('newPass').value = '';
  await loadAccess();
}, 'User added');
$('users').addEventListener('change', e => attempt(async () => {
  try { await api(userPath(e.target.dataset.user), { role: e.target.value }, 'PUT'); } finally { await loadAccess(); }
}, 'Role changed'));
actions.resetPassword = b => {
  const password = prompt(`New password for ${b.dataset.name}:`);
  if (password) attempt(() => api(userPath(b.dataset.name), { password }, 'PUT'), 'Password set');
};
actions.removeUser = b => {
  if (confirm(`Remove ${b.dataset.name}?`)) attempt(async () => { await api(userPath(b.dataset.name), undefined, 'DELETE'); await loadAccess(); });
};
actions.addToken = () => attempt(async () => {
  const t = await api('/api/v1/auth/tokens', { name: $('tokenName').value, role: $('tokenRole').value });
  $('tokenShown').textContent = 'Copy it now, it is not shown again:\n' + t.token;
  $('tokenShown').hidden = false;
  $('tokenName').value = '';
  await loadAccess();
});
actions.removeToken = b => {
  if (confirm(`Revoke ${b.dataset.name}?`)) attempt(async () => { await api('/api/v1/auth/tokens/' + encodeURIComponent(b.dataset.name), undefined, 'DELETE'); await loadAccess(); });
};
$('guestOn').addEventListener('change', e => attempt(() => api('/api/v1/auth/settings', { guest_enabled: e.target.checked }, 'PUT'), 'Saved'));
$('noAuth').addEventListener('change', e => attempt(() => api('/api/v1/auth/settings', { no_auth: e.target.checked }, 'PUT'), 'Saved'));
$('perVM').addEventListener('change', e => attempt(() => api('/api/v1/server', { shared_agent_token_disabled: e.target.checked }, 'PUT'), 'Saved'));
actions.newAgentToken = () => {
  if (confirm('Replace the shared agent token? Agents using it must be installed again.')) {
    attempt(() => api('/api/v1/auth/settings', { regenerate_token: true }, 'PUT'), 'Replaced');
  }
};

// ---- network
async function loadNetwork() {
  const s = await api('/api/v1/server');
  $('tlsOn').checked = s.tls_enabled;
  $('tlsOnly').checked = s.https_only;
  $('frames').value = s.frame_ancestors.join('\n');
  $('cors').value = s.cors_origins.join('\n');
  $('fingerprint').textContent = s.tls_enabled ? 'Certificate SHA-256: ' + s.fingerprint : '';
}
actions.saveNetwork = () => attempt(async () => {
  const res = await api('/api/v1/server', { tls_enabled: $('tlsOn').checked, https_only: $('tlsOnly').checked, frame_ancestors: lines('frames'), cors_origins: lines('cors') }, 'PUT');
  $('netMsg').textContent = res.restarting ? 'Restarting the server…' : 'Saved.';
  setTimeout(() => attempt(loadNetwork), res.restarting ? 5000 : 100);
});

// ---- backup
actions.backup = () => attempt(async () => {
  const res = await request('/api/v1/backup/export?include_auth=' + $('withAuth').checked);
  if (!res.ok) throw new Error('Backup failed');
  const a = document.createElement('a');
  a.href = URL.createObjectURL(await res.blob());
  a.download = `pfc-backup-${new Date().toISOString().slice(0, 10)}.json`;
  a.click();
  URL.revokeObjectURL(a.href);
});
actions.pickRestore = () => $('restoreFile').click();
$('restoreFile').addEventListener('change', e => attempt(async () => {
  const file = e.target.files[0];
  e.target.value = '';
  if (!file) return;
  const text = await file.text();
  const info = await api('/api/v1/backup/inspect', text);
  const warning = info.is_newer_schema || info.is_downgrade ? '\nIt comes from a newer version: some settings will be ignored.' : '';
  if (!confirm(`Restore ${file.name}? The current configuration is saved first.${warning}`)) return;
  await api('/api/v1/backup/restore', text);
  await load();
  $('backupMsg').textContent = 'Restored.';
}));
