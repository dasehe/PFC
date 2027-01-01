// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// The overview as curves: for every group of fans, what its curve asks at each
// temperature with where it stands now, and temperature and speed over time.
let fanView = localStorage.getItem('pfc.fanView') === 'curves' ? 'curves' : 'cards';

const lineColors = ['var(--accent)', 'var(--ok)', 'var(--warn)', 'var(--text)', 'var(--muted)'];

// The groups on screen: those of the subprofile in use, else fans that share a
// curve or a speed.
function curveGroups() {
  const p = status.preset === 'custom' && profileList().find(x => x.id === cfg.cooling_profile);
  if (p) {
    const out = p.groups.map(g => ({ key: `${p.id}:${g.name}`, name: g.name, mode: g.mode, manual: g.manual_pwm, curve_id: g.curve_id, fans: cfg.fans.filter(f => g.fans.includes(f.id)) }));
    const rest = cfg.fans.filter(f => !p.groups.some(g => g.fans.includes(f.id)));
    return arranged('group', rest.length ? [...out, { key: `${p.id}:`, name: 'Not in a group', mode: '', fans: rest }] : out, g => g.key);
  }
  const by = new Map();
  for (const f of cfg.fans) {
    const manual = f.mode === 'manual', key = manual ? `speed:${f.manual_pwm}` : `curve:${f.curve_id}`;
    if (!by.has(key)) by.set(key, { key, mode: manual ? 'manual' : 'curve', manual: f.manual_pwm, curve_id: f.curve_id, fans: [] });
    by.get(key).fans.push(f);
  }
  return arranged('group', [...by.values()].map(g => ({ ...g, name: g.fans.map(f => f.name || f.id).join(', ') })), g => g.key);
}

// What the curve asks, 20 to 100 °C, and a dot for what the fans do now.
function actionCurve(points, temp, duty) {
  const x = t => 34 + (Math.min(100, Math.max(20, t)) - 20) * 4, y = p => 170 - p * 1.6;
  const sorted = [...points].sort((a, b) => a.temp_c - b.temp_c);
  const line = [`${x(20)},${y(sorted[0]?.pwm || 0)}`, ...sorted.map(p => `${x(p.temp_c)},${y(p.pwm)}`), `${x(100)},${y(sorted.at(-1)?.pwm || 0)}`].join(' ');
  return html`<svg class="action" viewBox="0 0 372 190" role="img" aria-label="Curve: power at each temperature">
    ${[0, 50, 100].map(p => html`<line class="grid" x1="34" x2="354" y1="${y(p)}" y2="${y(p)}" /><text x="30" y="${y(p) + 4}" text-anchor="end">${p}%</text>`)}
    ${[20, 40, 60, 80, 100].map(t => html`<text x="${x(t)}" y="186" text-anchor="middle">${t}°</text>`)}
    <polyline points="${line}" />
    ${temp ? html`<line class="now" x1="${x(temp)}" x2="${x(temp)}" y1="${y(100)}" y2="${y(0)}" /><circle cx="${x(temp)}" cy="${y(duty)}" r="6" />` : ''}
  </svg>`;
}

function sensorNames(curve) {
  return curve.sources.map(s => s.source === 'gpus' ? 'graphics cards' : s.source === 'host' ? alias('host:' + s.sensor_id, status.temps.find(t => t.id === s.sensor_id)?.label || s.sensor_id) : `${status.vms?.[s.source.slice(3)]?.sensors?.find(x => x.id === s.sensor_id)?.label || s.sensor_id} (${s.source.slice(3)})`).join(curve.combine_mode === 'avg' ? ' + ' : ', ');
}

// The temperature a curve is reading now, from what the page knows.
function curveReading(curve) {
  const values = curve.sources.flatMap(s => s.source === 'gpus' ? gpuList().map(g => g.temp_edge_c)
    : s.source === 'host' ? status.temps.filter(t => t.id === s.sensor_id).map(t => t.temp_c)
      : (status.vms?.[s.source.slice(3)]?.sensors || []).filter(x => x.id === s.sensor_id).map(x => x.temp_c)).filter(v => v > 0);
  if (!values.length) return 0;
  return curve.combine_mode === 'avg' ? values.reduce((a, b) => a + b, 0) / values.length : Math.max(...values);
}

// The cards of the virtual machines, with the same two pictures.
function cardCurves(cards) {
  cards.forEach((g, i) => {
    const c = (cfg.gpu_controls || []).find(x => x.id === g.key) || { mode: 'auto' };
    const drive = g.fan_control === false || status.mode === 'bios' ? 'auto' : c.mode;
    const curve = drive === 'curve' && cfg.curves.find(x => x.id === c.curve_id);
    const temp = curve ? curveReading(curve) : g.temp_edge_c;
    $(`gnow-${i}`).textContent = `${Math.round(g.temp_edge_c)} °C · fan ${g.fan_pct} %${g.fan_rpm ? ` · ${g.fan_rpm} RPM` : ''}`;
    paint($(`gcurve-${i}`), curve ? actionCurve(curve.points, temp, g.fan_pct)
      : drive === 'fixed' ? actionCurve([{ temp_c: 20, pwm: c.fixed_pwm }], 0, 0)
        : html`<p class="muted">${g.fan_control === false ? `Fan control not available: ${g.note || 'not supported'}.` : status.mode === 'bios' ? 'The motherboard is in control: the driver manages the card.' : 'The card driver controls this fan.'}</p>`);
    $(`gsrc-${i}`).textContent = curve ? `Follows: ${sensorNames(curve)}` : drive === 'fixed' ? `Fixed at ${c.fixed_pwm} %` : '';
  });
}

// What can be changed about a group, folded under its pictures: its curve or
// speed, and each of its fans, as in the cards. Kept until "Save".
function groupSettings(g) {
  const fold = `c:group:${g.key}`;
  const curve = g.mode === 'curve' && cfg.curves.find(c => c.id === g.curve_id);
  const manual = g.mode === 'manual' && g.fans[0];
  const attr = curve && html`data-vc="${curve.id}"`;
  const others = curve && profileList().flatMap(p => p.groups.filter(x => x.curve_id === curve.id && `${p.id}:${x.name}` !== g.key).map(x => `${p.name} · ${x.name}`));
  return html`<details class="admin lockable groupSettings" data-fan-details="${fold}" ${openFans.has(fold) ? 'open' : ''}><summary>Settings</summary>
    ${curve && curve.profile ? html`<p class="muted">This curve belongs to a behaviour and is read only.</p>` : ''}
    ${curve && !curve.profile ? html`${others.length ? html`<p class="muted">Also used by: ${others.join(', ')}</p>` : ''}
      <div class="points">${curvePointRows(curve.points, attr, 'removeViewPoint', 'insertViewPoint')}<button type="button" class="link" data-act="addViewPoint" ${attr}>+ point</button></div>
      <details data-response="vs-${curve.id}" ${openResponse.has(`vs-${curve.id}`) ? 'open' : ''}><summary>Sensors: ${curve.sources.length} chosen</summary><div>${sensorChoices(curve, attr)}</div></details>
      ${responseSettings(curve, attr, `vr-${curve.id}`)}` : ''}
    ${manual ? html`<label class="row">Fixed speed <input type="number" min="0" max="100" data-vfixed="${g.fans.map(f => f.id).join(',')}" value="${manual.manual_pwm}" /> %</label>` : ''}
    ${status.preset === 'custom' && cfg.cooling_profile ? html`<button type="button" class="link" data-act="editProfile" data-id="${cfg.cooling_profile}">Change which fans are in each group</button>` : ''}
    <h3>Fans</h3>${g.fans.map(f => fanSettings(f, cfg.fans.indexOf(f), 'c:'))}</details>`;
}

function editViewCurve(id, change) {
  const curve = cfg.curves.find(c => c.id === id);
  if (!curve || curve.profile) return;
  change(curve);
  markDirty();
  renderCurvesView();
  renderCooling();
}
$('curvesView').addEventListener('change', e => {
  const { vc, vfixed, point, key, source, sensor } = e.target.dataset;
  if (vfixed !== undefined) {
    const pct = Math.min(100, Math.max(0, Math.round(+e.target.value || 0)));
    for (const f of cfg.fans) if (vfixed.split(',').includes(f.id)) f.manual_pwm = pct;
    markDirty();
    return renderCurvesView();
  }
  if (vc === undefined) return;
  editViewCurve(vc, curve => {
    if (source !== undefined) {
      curve.sources = curve.sources.filter(s => !(s.source === source && (s.sensor_id || '') === sensor));
      if (e.target.checked) curve.sources.push({ source, sensor_id: sensor });
    } else if (point !== undefined) {
      const moved = curve.points[+point];
      moved[key] = Math.min(100, Math.max(key === 'temp_c' ? 20 : 0, Math.round(+e.target.value || 0)));
      settle(curve.points, moved);
    } else if (responseKeys.includes(key)) setResponse(curve, key, e.target.value);
  });
});
actions.addViewPoint = b => editViewCurve(b.dataset.vc, curve => insertPoint(curve.points, curve.points.length - 1));
actions.insertViewPoint = b => editViewCurve(b.dataset.vc, curve => insertPoint(curve.points, +b.dataset.point));
actions.removeViewPoint = b => editViewCurve(b.dataset.vc, curve => {
  if (curve.points.length > 1) curve.points.splice(+b.dataset.point, 1);
});

function renderCurvesView() {
  const cards = gpuList();
  const on = advanced && fanView === 'curves' && (cfg.fans.length > 0 || cards.length > 0);
  $('gpuSection').hidden = on || !cards.length;
  $('fans').hidden = on;
  $('curvesView').hidden = !on;
  document.querySelectorAll('#fanViews button').forEach(b => b.classList.toggle('active', b.dataset.view === fanView));
  $('fanViews').hidden = $('fanViews').previousElementSibling.hidden = !cfg.fans.length && !cards.length;
  if (!on) return;
  // Keep open what is open now: the toggle event may not have arrived yet.
  $('curvesView').querySelectorAll('[data-fan-details]').forEach(d => (d.open ? openFans.add(d.dataset.fanDetails) : openFans.delete(d.dataset.fanDetails)));
  const groups = curveGroups();
  // The frame changes only with the groups; what moves is filled in below.
  // Without headings the graphics cards share the grid of the groups.
  const mixed = layout.shape === 'flat';
  const groupCards = groups.map((g, k) => html`<div class="card curveCard" ${sortable('group', g.key)}>${movers('group', g.name)}
    <div class="row between wrap"><h2>${g.name}</h2><span class="muted" id="cnow-${k}"></span></div>
    <div class="curveRow"><div><div id="ccurve-${k}"></div><div class="muted small" id="csrc-${k}"></div></div><div class="plot" id="ctime-${k}"></div></div>${groupSettings(g)}</div>`);
  const cardCards = arranged('gpu', cards.map((g, i) => ({ g, i })), x => x.g.key).map(({ g, i }) => html`<div class="card curveCard" ${mixed ? sortable('group', `gpu:${g.key}`) : sortable('gpu', g.key)}>${movers(mixed ? 'group' : 'gpu', g.name)}
    <div class="row between wrap"><h2>${g.name} <span class="tag">${g.vm}</span></h2><span class="muted" id="gnow-${i}"></span></div>
    <div class="curveRow"><div><div id="gcurve-${i}"></div><div class="muted small" id="gsrc-${i}"></div></div><div class="plot" id="gtime-${i}"></div></div>
    <details class="admin lockable groupSettings" data-fan-details="c:gpu:${g.key}" ${openFans.has(`c:gpu:${g.key}`) ? 'open' : ''}><summary>Settings</summary>${gpuControl(g, i)}</details></div>`);
  paint($('curvesView'), mixed
    ? html`<div class="curveGrid">${arranged('group', [...groupCards.map((m, k) => ({ m, id: groups[k].key })), ...cardCards.map((m, k) => ({ m, id: `gpu:${arranged('gpu', cards, g => g.key)[k].key}` }))], x => x.id).map(x => x.m)}</div>`
    : html`<div class="curveGrid">${groupCards}</div>${cards.length ? html`<h2 class="section">Virtual machine GPUs</h2>` : ''}<div class="curveGrid">${cardCards}</div>`);
  groups.forEach((g, k) => {
    const live = g.fans.map(f => status.fans.find(s => s.id === f.id)).filter(Boolean);
    const temp = live[0]?.source_temp_c || 0, duty = live[0]?.target_pwm || 0;
    const curve = g.mode === 'curve' && cfg.curves.find(c => c.id === g.curve_id);
    const bios = status.mode === 'bios';
    $(`cnow-${k}`).textContent = bios ? 'The motherboard is in control' : `${temp ? `${Math.round(temp)} °C → ` : ''}${duty} % · ${live.map(s => s.rpm).join(' / ')} RPM`;
    paint($(`ccurve-${k}`), bios ? '' : curve ? actionCurve(curve.points, temp, duty)
      : g.mode === 'manual' ? actionCurve([{ temp_c: 20, pwm: g.manual }], 0, 0) : html`<p class="muted">No curve.</p>`);
    $(`csrc-${k}`).textContent = bios ? '' : curve ? `Follows: ${sensorNames(curve)}` : g.mode === 'manual' ? `Fixed at ${g.manual} %` : '';
  });
  cardCurves(cards);
  drawGroupCharts();
  $('curvesView').querySelectorAll('details[open] [data-cal]').forEach(drawCalibration);
  if (cfg.mode === 'bios') $('curvesView').querySelectorAll('input, select').forEach(el => { el.disabled = true; });
}

// Temperature, fan and load of each card over time, in its card of either view.
function drawCardCharts() {
  const span = liveSeconds[liveRange], end = liveSamples.at(-1)?.t || 0, recent = liveSamples.filter(s => s.t >= end - span);
  const range = $('liveRanges').querySelector('.active')?.textContent || '';
  gpuList().forEach((g, i) => {
    const key = `GPU ${g.vm}`, series = field => recent.filter(s => s[field]?.[key] !== undefined).map(s => [s.t, s[field][key]]);
    for (const box of [$(`glive-${i}`), $(`gtime-${i}`)]) {
      // What is not on screen is not drawn: it would take a wrong width.
      if (!box || !box.offsetParent) continue;
      const temps = series('temps'), fan = series('card_fan'), load = series('load');
      if (temps.length < 2) { box.innerHTML = '<div class="muted">Collecting data…</div>'; continue; }
      const legend = html`<div class="legend muted">${fan.length ? html`<span class="speed">● Fan</span>` : ''}${load.length ? html`<span class="line4">● Load</span>` : ''}<span class="temp">● Temperature: <b>${Math.round(temps.at(-1)[1])} °C</b></span></div>`;
      drawChart(box, [{ name: 'Fan', color: 'var(--accent)', points: fan }, { name: 'Load', color: 'var(--muted)', points: load }, { name: 'Temperature', color: 'var(--hot)', points: temps, right: true, unit: ' °C' }],
        { extra: String(legend), x0: end - span, x1: end, height: box.id.startsWith('gtime') ? layout.compact ? 120 : 180 : layout.compact ? 56 : 96, unit: ' %', max: 100, label: t => new Date(t * 1000).toLocaleTimeString(), when: t => t === end ? 'now' : t === end - span ? `−${range}` : '' });
    }
  });
}

function drawGroupCharts() {
  drawCardCharts();
  if (!advanced || fanView !== 'curves') return;
  const span = liveSeconds[liveRange], end = liveSamples.at(-1)?.t || 0, recent = liveSamples.filter(s => s.t >= end - span);
  const keys = new Map(), seen = new Set();
  for (const f of cfg.fans) {
    // The history names a fan by its name, adding the id when two share it.
    let key = f.name || f.id;
    if (seen.has(key)) key += ` (${f.id})`;
    seen.add(key);
    keys.set(f.id, key);
  }
  const range = $('liveRanges').querySelector('.active')?.textContent || '';
  curveGroups().forEach((g, k) => {
    const box = $(`ctime-${k}`);
    if (!box || !g.fans.length) return;
    const speeds = g.fans.map((f, n) => ({ name: f.name || f.id, color: lineColors[n % lineColors.length], points: recent.filter(s => s.rpm?.[keys.get(f.id)] !== undefined).map(s => [s.t, s.rpm[keys.get(f.id)]]) }));
    if (speeds[0].points.length < 2) return (box.innerHTML = '<div class="muted">Collecting data…</div>');
    const temps = recent.map(s => [s.t, s.fan_temps?.[keys.get(g.fans[0].id)] ?? s.temps?.CPU]).filter(p => p[1] !== undefined);
    const legend = html`<div class="legend muted">${speeds.map((s, n) => html`<span class="line${n % lineColors.length}">● ${s.name}</span>`)}<span class="temp">● Temperature</span></div>`;
    drawChart(box, [...speeds, { name: 'Temperature', color: 'var(--hot)', points: temps, right: true, unit: ' °C' }], { extra: String(legend), x0: end - span, x1: end, height: layout.compact ? 120 : 180, unit: ' RPM',
      label: t => new Date(t * 1000).toLocaleTimeString(), when: t => t === end ? 'now' : t === end - span ? `−${range}` : '' });
  });
}

$('fanViews').addEventListener('click', e => {
  const view = e.target.dataset.view;
  if (!view) return;
  fanView = view;
  localStorage.setItem('pfc.fanView', view);
  renderOverview();
  updateLive();
});
