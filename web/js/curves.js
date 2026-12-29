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
    return rest.length ? [...out, { key: `${p.id}:`, name: 'Not in a group', mode: '', fans: rest }] : out;
  }
  const by = new Map();
  for (const f of cfg.fans) {
    const manual = f.mode === 'manual', key = manual ? `speed:${f.manual_pwm}` : `curve:${f.curve_id}`;
    if (!by.has(key)) by.set(key, { key, mode: manual ? 'manual' : 'curve', manual: f.manual_pwm, curve_id: f.curve_id, fans: [] });
    by.get(key).fans.push(f);
  }
  return [...by.values()].map(g => ({ ...g, name: g.fans.map(f => f.name || f.id).join(', ') }));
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
  return curve.sources.map(s => s.source === 'gpus' ? 'graphics cards' : s.source === 'host' ? alias('host:' + s.sensor_id, status.temps.find(t => t.id === s.sensor_id)?.label || s.sensor_id) : s.source.slice(3)).join(curve.combine_mode === 'avg' ? ' + ' : ', ');
}

function renderCurvesView() {
  const on = fanView === 'curves' && cfg.fans.length > 0;
  $('fans').hidden = on;
  $('curvesView').hidden = !on;
  document.querySelectorAll('#fanViews button').forEach(b => b.classList.toggle('active', b.dataset.view === fanView));
  $('fanViews').hidden = !cfg.fans.length;
  if (!on) return;
  const groups = curveGroups();
  // The frame changes only with the groups; what moves is filled in below.
  paint($('curvesView'), html`${groups.map((g, k) => html`<div class="card curveCard">
    <div class="row between wrap"><h2>${g.name}</h2><span class="muted" id="cnow-${k}"></span></div>
    <div class="curveRow"><div><div id="ccurve-${k}"></div><div class="muted small" id="csrc-${k}"></div></div><div class="plot" id="ctime-${k}"></div></div></div>`)}`);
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
  drawGroupCharts();
}

function drawGroupCharts() {
  if (fanView !== 'curves') return;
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
    drawChart(box, [...speeds, { name: 'Temperature', color: 'var(--hot)', points: temps, right: true, unit: ' °C' }], { extra: String(legend), x0: end - span, x1: end, height: 180, unit: ' RPM',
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
