// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

function renderLive() {
  if (!statusData) return;
  document.getElementById('failSafePill').style.display = statusData.fail_safe ? 'inline-block' : 'none';
  syncAgentsFromHeartbeat();

  const hiddenSensors = new Set(cfg?.ui_prefs?.hidden_sensors || []);
  const hs = document.getElementById('hostSensors');
  const allTemps = statusData.temps || [];
  const visTemps = showHiddenSensors ? allTemps : allTemps.filter(t => !hiddenSensors.has(t.id));
  document.getElementById('showHiddenBtn').textContent = showHiddenSensors ? 'Hide hidden' : `Show hidden (${hiddenSensors.size})`;
  hs.innerHTML = visTemps.map(t => {
    const isH = hiddenSensors.has(t.id);
    const key = 'host:' + t.id;
    const name = sensorAlias(key, t.label);
    return `<div class="sensor-row" style="opacity:${isH ? 0.45 : 1}">
      <span>${name} <small style="color:var(--muted)">(${t.driver})</small></span>
      <span style="display:flex;align-items:center;gap:4px">
        <span class="sensor-temp">${t.temp_c.toFixed(1)} °C</span>
        <button onclick="editSensorAlias('${key}','${name.replace(/'/g,'')}')" style="padding:1px 5px;font-size:0.7rem" title="Rename">✎</button>
        <button onclick="toggleHideSensor('${t.id}')" style="padding:1px 5px;font-size:0.7rem" title="${isH ? 'Show' : 'Hide'}">${isH ? '+' : '×'}</button>
      </span>
    </div>`;
  }).join('') || '<span class="hint">No visible host sensors</span>';

  const liveVMs = statusData.vms || {};
  const cfgVMs = cfg?.vms || [];
  const vmNames = Array.from(new Set([...cfgVMs.map(v => v.name), ...Object.keys(liveVMs)]));

  document.getElementById('vmSensors').innerHTML = Object.values(liveVMs).map(vm => {
    const rows = (vm.sensors || []).map(s => {
      const key = `vm:${vm.vm_name}:${s.id}`;
      const name = sensorAlias(key, s.label || s.id);
      return `<div class="sensor-row">
        <span>${vm.vm_name} · ${name}</span>
        <span style="display:flex;align-items:center;gap:4px">
          <span class="sensor-temp">${s.temp_c.toFixed(1)} °C</span>
          <button onclick="editSensorAlias('${key}','${name.replace(/'/g,'')}')" style="padding:1px 5px;font-size:0.7rem" title="Rename">✎</button>
        </span>
      </div>`;
    }).join('');
    return `<div class="sensor-row"><strong>${vm.vm_name}</strong><span class="pill ok">${vm.version || 'online'}</span></div>${rows}`;
  }).join('') || '<span class="hint">No active VM telemetry</span>';

  document.getElementById('vmAdminList').innerHTML = vmNames.map(name => {
    const vc = cfgVMs.find(v => v.name === name) || { name, os: liveVMs[name]?.os || 'unknown', enabled: true };
    const live = liveVMs[name];
    const badge = !vc.enabled ? '<span class="pill warn">disabled</span>' : (live ? `<span class="pill ok">${live.version || 'online'}</span>` : '<span class="pill">offline</span>');
    return `<div class="sensor-row">
      <span style="display:flex;align-items:center;gap:6px">
        <input type="checkbox" ${vc.enabled ? 'checked' : ''} onchange="toggleVM('${name}','${vc.os}',this.checked)" style="width:auto" />
        <strong>${name}</strong> <small style="color:var(--muted)">(${vc.os})</small>
      </span>
      <span style="display:flex;align-items:center;gap:4px">
        ${badge}
        <button onclick="removeVM('${name}')" style="padding:1px 6px;font-size:0.7rem;color:var(--red)">×</button>
      </span>
    </div>`;
  }).join('') || '<span class="hint">No VMs configured</span>';

  (statusData.fans || []).forEach(f => {
    const rpmEl = document.getElementById('rpm-' + f.id);
    const pwmEl = document.getElementById('pwm-' + f.id);
    const barEl = document.getElementById('bar-' + f.id);
    if (rpmEl) rpmEl.textContent = f.rpm + ' RPM';
    if (pwmEl) pwmEl.textContent = cfg?.mode === 'bios' ? 'BIOS' : f.target_pwm + '%';
    const srctEl = document.getElementById('srct-' + f.id);
    if (srctEl) {
      if (typeof f.source_temp_c === 'number') {
        srctEl.textContent = `${f.source_temp_c.toFixed(1)} °C${f.source_label ? ` (${f.source_label})` : ''}`;
      } else {
        srctEl.textContent = f.source_label || '—';
      }
    }
    if (barEl) barEl.style.width = f.target_pwm + '%';
    const errEl = document.getElementById('ferr-' + f.id);
    if (errEl) errEl.textContent = f.last_error || '';
  });
  renderGPUs();
  renderIdentifyBox();
  applyModeLock();
  renderCalibrateBox();
}

// Some drivers report only a percentage, not RPM.
function gpuFanLabel(g) {
  if (g.fan_rpm > 0) return `${g.fan_rpm} RPM (${g.fan_pct}%)`;
  return g.fan_pct > 0 ? `${g.fan_pct}%` : 'Stopped / Auto';
}

function renderGPUs() {
  const grid = document.getElementById('gpusGrid');
  if (cfg?.mode === 'host') {
    lastGPUKeys = '';
    grid.innerHTML = '<span class="hint">Host Mode active — switch to VM+Host Mode to monitor &amp; control VM passthrough GPUs.</span>';
    return;
  }
  const items = [];
  Object.values(statusData?.vms || {}).forEach(vm => {
    (vm.gpus || []).forEach(g => items.push({ key: `vm:${vm.vm_name}:${g.id}`, location: `VM: ${vm.vm_name}`, ...g }));
  });
  if (!items.length) {
    lastGPUKeys = '';
    grid.innerHTML = '<span class="hint">No active GPUs reported (check VM agent)</span>';
    return;
  }
  const keys = items.map(i => i.key + ':' + i.fan_control).join(',');
  if (keys === lastGPUKeys) {
    items.forEach(g => {
      const safeId = g.key.replace(/[^a-zA-Z0-9_-]/g, '_');
      const hs = g.temp_hotspot_c ? ` · Hotspot: <strong>${g.temp_hotspot_c.toFixed(0)} °C</strong>` : '';
      const fanLabel = gpuFanLabel(g);
      const tEl = document.getElementById('gtemp-' + safeId);
      const fEl = document.getElementById('gfan-' + safeId);
      const bEl = document.getElementById('gbar-' + safeId);
      if (tEl) tEl.innerHTML = `<strong>${g.temp_edge_c.toFixed(1)} °C</strong>${hs}`;
      if (fEl) fEl.textContent = fanLabel;
      if (bEl) bEl.style.width = (g.fan_pct || 0) + '%';
    });
    return;
  }
  lastGPUKeys = keys;
  const gpuCtrls = cfg?.gpu_controls || [];
  grid.innerHTML = items.map(g => {
    const hs = g.temp_hotspot_c ? ` · Hotspot: <strong>${g.temp_hotspot_c.toFixed(0)} °C</strong>` : '';
    const fanLabel = gpuFanLabel(g);
    const ctrl = gpuCtrls.find(c => c.id === g.key) || { id: g.key, name: g.name, mode: 'auto', fixed_pwm: 50, curve_id: cfg?.curves?.[0]?.id || '', min_pwm: 0, max_pwm: 100 };
    const safeId = g.key.replace(/[^a-zA-Z0-9_-]/g, '_');
    return `
      <div class="fan-card">
        <div class="fan-head">
          <strong>${g.name}</strong>
          <span class="pill ok">${g.location}</span>
        </div>
        <div class="bar"><div id="gbar-${safeId}" style="width:${g.fan_pct || 0}%;background:var(--amber)"></div></div>
        <div class="field"><span>Temperature</span><span id="gtemp-${safeId}"><strong>${g.temp_edge_c.toFixed(1)} °C</strong>${hs}</span></div>
        <div class="field"><span>GPU Fan</span><strong id="gfan-${safeId}">${fanLabel}</strong></div>
        ${g.fan_control === false ? `<div class="hint">Fan control not available: ${g.note || 'not supported'}. The driver manages this fan.</div>` : ''}
        <div style="display:${g.fan_control === false ? 'none' : 'block'}">
        <div class="field"><span>Fan Mode</span>
          <select id="gmode-${safeId}" onchange="toggleGPUFields('${safeId}')">
            <option value="auto" ${ctrl.mode==='auto'?'selected':''}>Auto / Zero-RPM</option>
            <option value="fixed" ${ctrl.mode==='fixed'?'selected':''}>Manual</option>
            <option value="curve" ${ctrl.mode==='curve'?'selected':''}>Curve</option>
          </select>
        </div>
        <div class="field" id="gfixrow-${safeId}" style="display:${ctrl.mode==='fixed'?'flex':'none'}"><span>Fixed %</span><input id="gfix-${safeId}" type="number" min="0" max="100" value="${ctrl.fixed_pwm}" /></div>
        <div class="field" id="gcurverow-${safeId}" style="display:${ctrl.mode==='curve'?'flex':'none'}"><span>Curve</span>
          <select id="gcurve-${safeId}">
            ${(cfg?.curves || []).map(c => `<option value="${c.id}" ${c.id===ctrl.curve_id?'selected':''}>${c.name}</option>`).join('')}
          </select>
        </div>
        <button class="primary" onclick="applyGPUControl('${g.key}','${g.name.replace(/'/g,'')}','${safeId}')">Apply GPU Fan</button>
        </div>
      </div>
    `;
  }).join('');
}

function toggleGPUFields(safeId) {
  const m = document.getElementById('gmode-' + safeId).value;
  document.getElementById('gfixrow-' + safeId).style.display = m === 'fixed' ? 'flex' : 'none';
  document.getElementById('gcurverow-' + safeId).style.display = m === 'curve' ? 'flex' : 'none';
}

async function applyGPUControl(id, name, safeId) {
  const mode = document.getElementById('gmode-' + safeId).value;
  const fixed_pwm = +document.getElementById('gfix-' + safeId).value;
  const curve_id = document.getElementById('gcurve-' + safeId).value;
  const ctrl = { id, name, mode, fixed_pwm, curve_id, min_pwm: 0, max_pwm: 100 };
  await api('/api/v1/gpus/control', { method: 'POST', body: JSON.stringify(ctrl) });
  cfg.gpu_controls = (cfg.gpu_controls || []).filter(c => c.id !== id);
  cfg.gpu_controls.push(ctrl);
  setPill('ok', 'GPU Fan Applied');
  setTimeout(() => setPill('ok', 'Connected to ' + currentServerLabel()), 1500);
}

function renderDiscovered() {
  const el = document.getElementById('discoveredFans');
  const unadded = (hw?.fans || []).filter(f =>
    !cfg.fans.some(cf => cf.driver === f.driver && cf.device_path === f.device_path && cf.pwm_channel === f.pwm_channel)
  );
  if (!(hw?.fans || []).length) {
    el.innerHTML = '<span class="hint">None discovered.</span>';
    return;
  }
  if (!unadded.length) {
    el.innerHTML = '<span class="hint">All discovered PWM channels are already added to Monitor. Remove one to discover/add it again.</span>';
    return;
  }
  el.innerHTML = unadded.map(f => `<div class="sensor-row">
    <span>${f.label} <small style="color:var(--muted)">(pwm${f.pwm_channel} · ${f.rpm} RPM)</small></span>
    <span style="display:flex;gap:4px">
      ${f.pwm_channel > 0 ? `<button onclick='identifyOne(${JSON.stringify(f)})' style="padding:3px 7px;font-size:0.75rem">Test</button>` : ''}
      ${f.pwm_channel > 0 ? `<button onclick='addFan(${JSON.stringify(f)})' style="padding:3px 7px;font-size:0.75rem">+ Add</button>` : `<span class="pill">RPM only</span>`}
    </span>
  </div>`).join('');
}

async function identifyOne(f) {
  if (!confirm(`Pulse "${f.label}" (pwm${f.pwm_channel}) at 90% for 10s? Other fans will drop to minimum speed during the test.`)) return;
  wizard = null;
  await api('/api/v1/fans/identify', {
    method: 'POST',
    body: JSON.stringify({ driver: f.driver, device_path: f.device_path, pwm_channel: f.pwm_channel, test_pwm: 90, duration_s: 10 })
  });
  await pollStatus();
}

async function stopIdentify() {
  wizard = null;
  await api('/api/v1/fans/identify', { method: 'POST', body: JSON.stringify({ stop: true }) });
  await pollStatus();
}

async function startWizard() {
  const list = (hw?.fans || []).filter(f =>
    f.pwm_channel > 0 &&
    !cfg.fans.some(cf => cf.driver === f.driver && cf.device_path === f.device_path && cf.pwm_channel === f.pwm_channel)
  );
  if (!list.length) return;
  if (!confirm(`Start Auto-Identify wizard for ${list.length} unconfigured PWM channel(s)? Each fan will pulse at high speed briefly.`)) return;
  wizard = { list, idx: 0 };
  await runWizardStep();
}

async function runWizardStep() {
  if (!wizard || wizard.idx >= wizard.list.length) {
    await stopIdentify();
    return;
  }
  const f = wizard.list[wizard.idx];
  await api('/api/v1/fans/identify', {
    method: 'POST',
    body: JSON.stringify({ driver: f.driver, device_path: f.device_path, pwm_channel: f.pwm_channel, test_pwm: 95, duration_s: 20 })
  });
  await pollStatus();
}

async function saveWizardAlias() {
  const id = statusData?.identify;
  if (!id) return;
  const alias = document.getElementById('wizAlias')?.value?.trim();
  if (alias) {
    let existing = cfg.fans.find(cf => cf.driver === id.driver && cf.device_path === id.device_path && cf.pwm_channel === id.pwm_channel);
    if (!existing) {
      existing = {
        id: `${id.driver}-pwm${id.pwm_channel}`, name: alias, driver: id.driver, device_path: id.device_path,
        pwm_channel: id.pwm_channel, fan_channel: id.pwm_channel, mode: 'curve', min_pwm: 25, max_pwm: 100,
        curve_id: cfg.curves[0]?.id || '', manual_pwm: 50, enabled: true
      };
      cfg.fans.push(existing);
    } else {
      existing.name = alias;
    }
    await saveConfig();
    renderAll();
  }
  if (wizard) {
    wizard.idx++;
    await runWizardStep();
  } else {
    await stopIdentify();
  }
}

function renderIdentifyBox() {
  const box = document.getElementById('identifyBox');
  const id = statusData?.identify;
  if (!id || !id.active) {
    box.style.display = 'none';
    return;
  }
  const existing = cfg.fans.find(cf => cf.driver === id.driver && cf.device_path === id.device_path && cf.pwm_channel === id.pwm_channel);
  const delta = id.current_rpm - id.baseline_rpm;
  const noFan = id.baseline_rpm === 0 && id.current_rpm === 0;
  const stepLabel = wizard ? `Step ${wizard.idx + 1}/${wizard.list.length} · ` : '';
  box.style.display = 'block';
  box.innerHTML = `
    <div style="font-size:0.85rem;font-weight:700;margin-bottom:4px">${stepLabel}Testing ${id.driver} pwm${id.pwm_channel} @ ${id.test_pwm}%</div>
    <div class="hint" style="margin-bottom:8px">
      RPM: <strong>${id.baseline_rpm}</strong> → <strong>${id.current_rpm}</strong> (${delta >= 0 ? '+' : ''}${delta} RPM)
      ${noFan ? ' · <span style="color:var(--amber)">0 RPM (no fan / unconnected)</span>' : ''}
    </div>
    <div class="controls">
      <input id="wizAlias" placeholder="Friendly name (e.g. Front Intake)" value="${existing ? existing.name : ''}" style="flex:1;min-width:140px" />
      <button class="save" onclick="saveWizardAlias()">${wizard ? 'Save & Next' : 'Save Alias'}</button>
      ${wizard ? `<button onclick="wizard.idx++;runWizardStep()">Skip</button>` : ''}
      <button class="danger" onclick="stopIdentify()">Stop</button>
    </div>
  `;
}
