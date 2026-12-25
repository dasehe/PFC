// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

function addFan(f) {
  const id = `${f.driver}-pwm${f.pwm_channel}`;
  cfg.fans.push({
    id, name: f.label, driver: f.driver, device_path: f.device_path,
    pwm_channel: f.pwm_channel, fan_channel: f.fan_channel, mode: 'curve',
    min_pwm: 20, max_pwm: 100, curve_id: cfg.curves[0]?.id || '', manual_pwm: 50, enabled: true
  });
  renderAll();
}

function renderFans() {
  const grid = document.getElementById('fansGrid');
  grid.innerHTML = cfg.fans.map((f, idx) => {
    const fMode = f.mode || 'curve';
    return `
    <div class="fan-card">
      <div class="fan-head">
        <input value="${f.name}" onchange="cfg.fans[${idx}].name=this.value" style="font-weight:700;width:150px" />
        <span id="rpm-${f.id}" class="fan-rpm">-- RPM</span>
      </div>
      <div class="bar"><div id="bar-${f.id}" style="width:0%"></div></div>
      <div id="ferr-${f.id}" class="hint" style="color:var(--red)"></div>
      <div class="field"><span>Type</span>
        <select onchange="setFanKind(${idx}, this.value)">
          <option value="fan" ${f.kind!=='pump'?'selected':''}>Fan</option>
          <option value="pump" ${f.kind==='pump'?'selected':''}>AIO pump (never stops)</option>
        </select>
      </div>
      <div class="field"><span>Target PWM</span><strong id="pwm-${f.id}">--%</strong></div>
      <div class="field"><span>Source Temp</span><strong id="srct-${f.id}" style="color:var(--text)">--</strong></div>
      <div class="field"><span>Enabled</span><input type="checkbox" ${f.enabled ? 'checked' : ''} onchange="cfg.fans[${idx}].enabled=this.checked" style="width:auto" /></div>
      <div class="field"><span>Mode</span>
        <select onchange="cfg.fans[${idx}].mode=this.value;renderFans()">
          <option value="curve" ${fMode==='curve'?'selected':''}>Curve</option>
          <option value="manual" ${fMode==='manual'?'selected':''}>Manual</option>
        </select>
      </div>
      <div class="field" style="display:${fMode==='curve'?'flex':'none'}"><span>Curve</span>
        <select onchange="cfg.fans[${idx}].curve_id=this.value">
          ${cfg.curves.map(c => `<option value="${c.id}" ${c.id === f.curve_id ? 'selected' : ''}>${c.name}</option>`).join('')}
        </select>
      </div>
      <div class="field" style="display:${fMode==='manual'?'flex':'none'}"><span>Fixed %</span><input type="number" min="0" max="100" value="${f.manual_pwm}" onchange="cfg.fans[${idx}].manual_pwm=+this.value" /></div>
      <div class="field"><span>Min / Max %</span>
        <span>
          <input type="number" min="0" max="100" value="${f.min_pwm}" onchange="cfg.fans[${idx}].min_pwm=+this.value" style="width:60px" />
          <input type="number" min="0" max="100" value="${f.max_pwm}" onchange="cfg.fans[${idx}].max_pwm=+this.value" style="width:60px" />
        </span>
      </div>
      <div class="field"><span>Start / Stop %</span>
        <span>
          <input type="number" min="0" max="100" value="${f.start_pwm||0}" onchange="cfg.fans[${idx}].start_pwm=+this.value" style="width:60px" />
          <input type="number" min="0" max="100" value="${f.stop_pwm||0}" onchange="cfg.fans[${idx}].stop_pwm=+this.value" style="width:60px" />
        </span>
      </div>
      <div class="field"><span>Eff Range %</span>
        <span>
          <input type="number" min="0" max="100" value="${f.eff_min_pwm||0}" onchange="cfg.fans[${idx}].eff_min_pwm=+this.value" style="width:60px" title="Raw PWM% for logical 0% (min RPM)" />
          <input type="number" min="0" max="100" value="${f.eff_max_pwm||100}" onchange="cfg.fans[${idx}].eff_max_pwm=+this.value" style="width:60px" title="Raw PWM% for logical 100% (max RPM plateau)" />
        </span>
      </div>
      ${f.calibration ? `<div class="hint" style="margin:0 0 4px">Measured: <b>${f.calibration}</b></div>` : '<div class="hint" style="margin:0 0 8px">Not calibrated yet</div>'}
      ${rpmChart(f.rpm_table)}
      <div class="controls">
        <button onclick="calibrateFan('${f.id}')" style="padding:3px 7px;font-size:0.75rem">Calibrate</button>
        <button onclick="moveFan(${idx},-1)" style="padding:3px 7px;font-size:0.75rem">▲</button>
        <button onclick="moveFan(${idx},1)" style="padding:3px 7px;font-size:0.75rem">▼</button>
        <button class="danger" onclick="if(confirm('Remove fan ${f.name}?')){cfg.fans.splice(${idx},1);renderAll();}">Remove</button>
      </div>
    </div>
  `}).join('') || '<span class="hint">No fans configured yet. Add a PWM channel in the Config tab.</span>';
}

// Measured speed for each duty, as recorded by the calibration.
function rpmChart(table) {
  if (!table || table.length < 2) return '';
  const top = Math.max(...table.map(p => p.rpm), 1);
  const pts = table.map(p => `${(p.pwm * 2.6 + 2).toFixed(1)},${(56 - p.rpm / top * 52).toFixed(1)}`).join(' ');
  const dots = table.map(p => `<circle cx="${p.pwm * 2.6 + 2}" cy="${56 - p.rpm / top * 52}" r="2.2" fill="#2f81f7"><title>${p.pwm}% = ${p.rpm} RPM</title></circle>`).join('');
  return `<svg viewBox="0 0 266 60" style="width:100%;margin-bottom:8px;background:#0d1117;border-radius:4px"><polyline fill="none" stroke="#2f81f7" stroke-width="1.5" points="${pts}"/>${dots}</svg>`;
}

function setFanKind(idx, kind) {
  const f = cfg.fans[idx];
  f.kind = kind;
  f.rpm_table = [];
  f.calibration = '';
  if (kind === 'pump') { f.min_pwm = Math.max(f.min_pwm || 0, 35); f.start_pwm = 0; f.stop_pwm = 0; f.eff_min_pwm = 0; f.eff_max_pwm = 100; }
  renderFans();
  applyModeLock();
}

// BIOS mode is read only: the motherboard decides.
function applyModeLock() {
  const bios = cfg?.mode === 'bios';
  document.getElementById('biosBanner').style.display = bios ? 'block' : 'none';
  document.getElementById('setupBanner').style.display = (cfg && !cfg.fans.length && isAdmin()) ? 'block' : 'none';
  ['fansGrid', 'gpusGrid'].forEach(id => {
    const el = document.getElementById(id);
    el.querySelectorAll('input, select, button').forEach(c => { c.disabled = bios; });
    el.style.opacity = bios ? '0.55' : '';
  });
  const curve = document.querySelector('[data-sec="curveCard"]');
  curve.style.pointerEvents = bios ? 'none' : '';
  curve.style.opacity = bios ? '0.55' : '';
}

function startSetup() {
  if (authState?.default_password) {
    alert('Change the default admin password first: the setup installs drivers as root.');
    openMyAccountModal();
    return;
  }
  switchTab('config');
  switchCfgPage('cooling');
  runFullAutoSetup();
}

async function calibrateFan(fanId) {
  const f = cfg.fans.find(x => x.id === fanId);
  const label = f ? f.name : fanId;
  const what = f?.kind === 'pump' ? 'The pump is measured from 30% to 100% and never stopped.' : 'The fan is measured from 100% down to stopped to find its real start, stop, minimum and maximum.';
  if (!confirm(`Calibrate "${label}"?\n${what} It takes a few minutes.`)) return;
  try {
    await api('/api/v1/config', { method: 'PUT', body: JSON.stringify(cfg) });
    await api('/api/v1/fans/calibrate', { method: 'POST', body: JSON.stringify({ fan_id: fanId }) });
  } catch (e) { alert(e.message); }
  await pollStatus();
}

async function stopCalibrate() {
  await api('/api/v1/fans/calibrate', { method: 'POST', body: JSON.stringify({ stop: true }) });
  await pollStatus();
}

function renderCalibrateBox() {
  const box = document.getElementById('calibrateBox');
  const cal = statusData?.calibrate;
  if (!cal || (!cal.active && !cal.done)) { box.style.display = 'none'; return; }
  const calKey = `${cal.fan_id}:${cal.summary}:${cal.error}:${cal.done}`;
  if (cal.done && dismissedCalKey === calKey) { box.style.display = 'none'; return; }
  if (cal.done && !cal.error && !lastCalDone) {
    lastCalDone = true;
    // Merge only the newly calibrated fan's measured values so unsaved edits (e.g. Min/Max %, curves, other fans) are never wiped.
    // Merge only the measured values so unsaved edits are never wiped.
    api('/api/v1/config').then(fresh => {
      const target = cfg?.fans?.find(x => x.id === cal.fan_id);
      const measured = fresh.fans.find(x => x.id === cal.fan_id);
      if (!target || !measured) return;
      for (const k of ['start_pwm', 'stop_pwm', 'eff_min_pwm', 'eff_max_pwm', 'min_rpm', 'max_rpm', 'min_pwm', 'rpm_table', 'calibration']) target[k] = measured[k];
      renderFans();
      applyModeLock();
    });
  }
  if (cal.active) { lastCalDone = false; dismissedCalKey = ''; }
  box.style.display = 'block';
  const body = cal.error
    ? `<strong style="color:var(--red)">Calibration aborted (${cal.fan_id})</strong>: ${cal.error}. Previous values kept.`
    : cal.active
    ? `<strong>Calibrating ${cal.fan_id}</strong> · ${cal.progress_pct || 0}% (${cal.phase}): ${cal.current_pwm}% → ${cal.current_rpm} RPM <button onclick="stopCalibrate()" style="padding:1px 8px;font-size:0.75rem;color:var(--red)">Stop</button>`
    : `<strong>Calibration complete (${cal.fan_id})</strong>: ${cal.summary}. Self-test deviation ${cal.error_pct}%.`;
  box.innerHTML = `<div style="display:flex;justify-content:space-between;align-items:center;gap:8px"><span>${body}</span><button onclick="dismissedCalKey='${calKey}';document.getElementById('calibrateBox').style.display='none'" title="Close" style="padding:1px 7px;font-size:0.78rem;flex-shrink:0">×</button></div>`;
}

function moveFan(idx, delta) {
  const to = idx + delta;
  if (to < 0 || to >= cfg.fans.length) return;
  [cfg.fans[idx], cfg.fans[to]] = [cfg.fans[to], cfg.fans[idx]];
  renderAll();
}

function addCurve() {
  const id = 'curve-' + Date.now().toString(36);
  cfg.curves.push({
    id, name: 'New Curve', combine_mode: 'max', sources: [],
    hysteresis_c: 2, ramp_up_pct_per_s: 15, ramp_down_pct_per_s: 5,
    points: [{ temp_c: 35, pwm: 25 }, { temp_c: 65, pwm: 60 }, { temp_c: 80, pwm: 100 }]
  });
  renderAll();
  document.getElementById('curveSelect').value = id;
  renderCurveEditor();
}

function renderCurveEditor() {
  const id = document.getElementById('curveSelect').value;
  const curve = cfg.curves.find(c => c.id === id);
  if (!curve) return;
  curve.points.sort((a, b) => a.temp_c - b.temp_c);

  const svg = document.getElementById('curveSvg');
  const pad = 32, W = 500 - pad * 2, H = 300 - pad * 2;
  const xOf = t => pad + (t / 100) * W;
  const yOf = p => pad + H - (p / 100) * H;
  const tOf = x => Math.max(0, Math.min(100, Math.round(((x - pad) / W) * 100)));
  const pOf = y => Math.max(0, Math.min(100, Math.round(((pad + H - y) / H) * 100)));

  let grid = '';
  for (let v = 0; v <= 100; v += 20) {
    grid += `<line x1="${xOf(v)}" y1="${pad}" x2="${xOf(v)}" y2="${pad+H}" stroke="#1f2937" />`;
    grid += `<text x="${xOf(v)}" y="${pad+H+16}" fill="#8b949e" font-size="10" text-anchor="middle">${v}°C</text>`;
    grid += `<line x1="${pad}" y1="${yOf(v)}" x2="${pad+W}" y2="${yOf(v)}" stroke="#1f2937" />`;
    grid += `<text x="${pad-6}" y="${yOf(v)+3}" fill="#8b949e" font-size="10" text-anchor="end">${v}%</text>`;
  }

  const pts = curve.points;
  const calcPoly = () => [
    `${xOf(0)},${yOf(pts[0]?.pwm ?? 50)}`,
    ...pts.map(pt => `${xOf(pt.temp_c)},${yOf(pt.pwm)}`),
    `${xOf(100)},${yOf(pts[pts.length-1]?.pwm ?? 50)}`
  ].join(' ');

  const circles = pts.map((pt, i) => {
    const cx = xOf(pt.temp_c), cy = yOf(pt.pwm);
    return `<g data-idx="${i}" style="cursor:grab">
      <circle class="hit" cx="${cx}" cy="${cy}" r="18" fill="transparent" />
      <circle class="dot" cx="${cx}" cy="${cy}" r="11" fill="#3b82f6" stroke="#fff" stroke-width="2" />
      <text x="${cx}" y="${cy + 3.5}" fill="#fff" font-size="10" font-weight="700" text-anchor="middle" style="pointer-events:none;user-select:none">${i + 1}</text>
    </g>`;
  }).join('');

  svg.innerHTML = `${grid}<polyline id="curvePoly" fill="none" stroke="#2f81f7" stroke-width="2.5" points="${calcPoly()}" />${circles}`;

  let dragIdx = -1, moved = false;
  svg.onpointerdown = e => {
    const grp = e.target.closest('g[data-idx]');
    if (grp) {
      dragIdx = +grp.dataset.idx; moved = false; svg.setPointerCapture(e.pointerId); e.preventDefault();
    } else if (e.button === 0) {
      const rect = svg.getBoundingClientRect();
      curve.points.push({ temp_c: tOf(((e.clientX - rect.left) / rect.width) * 500), pwm: pOf(((e.clientY - rect.top) / rect.height) * 300) });
      renderCurveEditor();
    }
  };
  svg.onpointermove = e => {
    if (dragIdx < 0) return;
    moved = true;
    const rect = svg.getBoundingClientRect();
    const pt = curve.points[dragIdx];
    pt.temp_c = tOf(((e.clientX - rect.left) / rect.width) * 500);
    pt.pwm = pOf(((e.clientY - rect.top) / rect.height) * 300);
    const cx = xOf(pt.temp_c), cy = yOf(pt.pwm);
    const grp = svg.querySelector(`g[data-idx="${dragIdx}"]`);
    if (grp) {
      grp.querySelectorAll('circle').forEach(c => { c.setAttribute('cx', cx); c.setAttribute('cy', cy); });
      const txt = grp.querySelector('text');
      if (txt) { txt.setAttribute('x', cx); txt.setAttribute('y', cy + 3.5); }
    }
    const tInp = document.querySelector(`#curvePointsList [data-pt-temp="${dragIdx}"]`);
    const pInp = document.querySelector(`#curvePointsList [data-pt-pwm="${dragIdx}"]`);
    if (tInp) tInp.value = pt.temp_c;
    if (pInp) pInp.value = pt.pwm;
    const poly = document.getElementById('curvePoly');
    if (poly) poly.setAttribute('points', calcPoly());
  };
  svg.onpointerup = () => { if (dragIdx >= 0) { dragIdx = -1; if (moved) renderCurveEditor(); } };
  svg.ondblclick = e => { const grp = e.target.closest('g[data-idx]'); if (grp && curve.points.length > 1) { curve.points.splice(+grp.dataset.idx, 1); renderCurveEditor(); } };
  svg.oncontextmenu = e => { const grp = e.target.closest('g[data-idx]'); if (grp && curve.points.length > 1) { e.preventDefault(); curve.points.splice(+grp.dataset.idx, 1); renderCurveEditor(); } };

  const ptsList = document.getElementById('curvePointsList');
  if (ptsList) {
    ptsList.innerHTML = pts.map((pt, i) => `
      <span class="pill" style="display:inline-flex;align-items:center;gap:4px;padding:3px 6px">
        <b style="display:inline-flex;align-items:center;justify-content:center;width:18px;height:18px;border-radius:50%;background:var(--accent);color:#fff;font-size:0.7rem">${i + 1}</b>
        <input data-pt-temp="${i}" type="number" min="0" max="100" value="${pt.temp_c}" onchange="cfg.curves.find(c=>c.id==='${curve.id}').points[${i}].temp_c=+this.value;renderCurveEditor()" style="width:48px;padding:2px 4px;font-size:0.75rem" />°C
        <input data-pt-pwm="${i}" type="number" min="0" max="100" value="${pt.pwm}" onchange="cfg.curves.find(c=>c.id==='${curve.id}').points[${i}].pwm=+this.value;renderCurveEditor()" style="width:48px;padding:2px 4px;font-size:0.75rem" />%
        ${pts.length > 1 ? `<button onclick="cfg.curves.find(c=>c.id==='${curve.id}').points.splice(${i},1);renderCurveEditor()" style="padding:0 5px;font-size:0.7rem;color:var(--red)">×</button>` : ''}
      </span>
    `).join('');
  }

  const allSources = [
    ...(statusData?.temps || []).map(t => ({ source: 'host', sensor_id: t.id, label: `Host: ${sensorAlias('host:'+t.id, t.label)}` })),
    ...Object.values(statusData?.vms || {}).flatMap(vm =>
      (vm.sensors || []).map(s => ({ source: 'vm:' + vm.vm_name, sensor_id: s.id, label: `VM (${vm.vm_name}): ${sensorAlias('vm:'+vm.vm_name+':'+s.id, s.label || s.id)}` }))
    )
  ];

  document.getElementById('curveProps').innerHTML = `
    <div class="field"><span>Name</span><input value="${curve.name}" oninput="renameCurve('${curve.id}',this.value)" /></div>
    <div class="field"><span>Combine</span>
      <select onchange="cfg.curves.find(c=>c.id==='${curve.id}').combine_mode=this.value">
        <option value="max" ${curve.combine_mode==='max'?'selected':''}>Max</option>
        <option value="avg" ${curve.combine_mode==='avg'?'selected':''}>Average</option>
      </select>
    </div>
    <div class="field" title="Short temperature spikes are averaged over this time"><span>Response time (s)</span><input type="number" min="0" max="120" value="${curve.response_s || 0}" onchange="cfg.curves.find(c=>c.id==='${curve.id}').response_s=+this.value" /></div>
    <div class="field"><span>Hysteresis (°C)</span><input type="number" step="0.5" value="${curve.hysteresis_c}" onchange="cfg.curves.find(c=>c.id==='${curve.id}').hysteresis_c=+this.value" /></div>
    <div class="field"><span>Ramp Up (%/s)</span><input type="number" value="${curve.ramp_up_pct_per_s}" onchange="cfg.curves.find(c=>c.id==='${curve.id}').ramp_up_pct_per_s=+this.value" /></div>
    <div class="field"><span>Ramp Down (%/s)</span><input type="number" value="${curve.ramp_down_pct_per_s}" onchange="cfg.curves.find(c=>c.id==='${curve.id}').ramp_down_pct_per_s=+this.value" /></div>
    <div style="font-size:0.82rem;color:var(--muted);margin:8px 0 4px">Temperature Sources</div>
    <div class="source-list">
      ${allSources.map(src => {
        const checked = (curve.sources || []).some(s => s.source === src.source && s.sensor_id === src.sensor_id);
        return `<label class="source-item"><input type="checkbox" ${checked ? 'checked' : ''} onchange="toggleSource('${curve.id}','${src.source}','${src.sensor_id}',this.checked)" /> ${src.label}</label>`;
      }).join('') || '<span class="hint">No sensors discovered</span>'}
    </div>
  `;
}

function renameCurve(id, val) {
  const c = cfg.curves.find(x => x.id === id);
  if (!c) return;
  c.name = val;
  const opt = document.querySelector(`#curveSelect option[value="${id}"]`);
  if (opt) opt.textContent = val;
  renderFans();
}

function toggleSource(curveId, source, sensorId, on) {
  const c = cfg.curves.find(x => x.id === curveId);
  c.sources = c.sources || [];
  if (on) {
    if (!c.sources.some(s => s.source === source && s.sensor_id === sensorId)) c.sources.push({ source, sensor_id: sensorId });
  } else {
    c.sources = c.sources.filter(s => !(s.source === source && s.sensor_id === sensorId));
  }
}
