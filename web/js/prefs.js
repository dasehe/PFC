// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

function exportConfig() {
  if (!cfg) return;
  const copy = JSON.parse(JSON.stringify(cfg));
  if (copy.server) {
    delete copy.server.auth_token;
    delete copy.server.auth_password_hash;
    delete copy.server.users;
  }
  const blob = new Blob([JSON.stringify(copy, null, 2)], { type: 'application/json' });
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = `pfc-config-${new Date().toISOString().slice(0,10)}.json`;
  a.click();
  URL.revokeObjectURL(a.href);
}

async function importConfig(input) {
  const file = input.files?.[0];
  if (!file) return;
  try {
    const parsed = JSON.parse(await file.text());
    if (!parsed || typeof parsed !== 'object' || !Array.isArray(parsed.curves)) throw new Error('Invalid PFC JSON');
    await api('/api/v1/config', { method: 'PUT', body: JSON.stringify(parsed) });
    await connect();
    setPill('ok', 'Config Imported');
    setTimeout(() => setPill('ok', 'Connected to ' + currentServerLabel()), 2000);
  } catch (e) {
    alert('Import failed: ' + e.message);
  } finally {
    input.value = '';
  }
}

function sensorAlias(key, fallback) {
  return cfg?.ui_prefs?.sensor_aliases?.[key] || fallback;
}

function editSensorAlias(key, current) {
  const next = prompt('Friendly alias for sensor (leave empty to reset):', current);
  if (next === null) return;
  ensureUIPrefs();
  if (next.trim()) cfg.ui_prefs.sensor_aliases[key] = next.trim();
  else delete cfg.ui_prefs.sensor_aliases[key];
  renderLive();
  renderCurveEditor();
}

function renderProfiles() {
  const isBIOS = cfg?.mode === 'bios';
  document.getElementById('profileGroup').style.display = isBIOS ? 'none' : 'flex';
  const profSel = document.getElementById('profileSelect');
  const matching = (cfg?.profiles || []).filter(p => p.mode === cfg?.mode);
  profSel.innerHTML = matching.map(p => `<option value="${p.id}" ${p.id === cfg.active_profile ? 'selected' : ''}>${p.name}</option>`).join('') || '<option value="">(None for this mode)</option>';
}

function renderAll() {
  document.getElementById('modeSelect').value = cfg.mode === 'manual' ? 'host' : cfg.mode;
  renderProfiles();
  const curveSel = document.getElementById('curveSelect');
  curveSel.innerHTML = (cfg.curves || []).map(c => `<option value="${c.id}">${c.name}</option>`).join('');
  renderDiscovered();
  renderFans();
  renderCurveEditor();
  applyUIPrefs();
  renderLive();
  applyModeLock();
}

function ensureUIPrefs() {
  cfg.ui_prefs = cfg.ui_prefs || {};
  const allKeys = Object.keys(SEC_LABELS);
  if (!cfg.ui_prefs.section_order || !cfg.ui_prefs.section_order.length) {
    cfg.ui_prefs.section_order = [...allKeys];
  } else {
    allKeys.forEach(k => { if (!cfg.ui_prefs.section_order.includes(k)) cfg.ui_prefs.section_order.push(k); });
  }
  cfg.ui_prefs.hidden_sections = cfg.ui_prefs.hidden_sections || [];
  cfg.ui_prefs.collapsed_sections = cfg.ui_prefs.collapsed_sections || [];
  cfg.ui_prefs.hidden_sensors = cfg.ui_prefs.hidden_sensors || [];
  cfg.ui_prefs.sensor_aliases = cfg.ui_prefs.sensor_aliases || {};
}

function applyUIPrefs() {
  ensureUIPrefs();
  const hidden = new Set(cfg.ui_prefs.hidden_sections);
  const collapsed = new Set(cfg.ui_prefs.collapsed_sections);
  cfg.ui_prefs.section_order.forEach(k => {
    const el = document.querySelector(`[data-sec="${k}"]`);
    if (!el) return;
    el.style.display = hidden.has(k) ? 'none' : '';
    el.classList.toggle('collapsed', collapsed.has(k));
    const span = el.querySelector('h2 > span');
    if (span) span.textContent = (collapsed.has(k) ? '▸ ' : '▾ ') + (SEC_LABELS[k] || k);
    if (el.parentElement && (el.parentElement.id === 'monLeft' || el.parentElement.id === 'monRight')) {
      el.parentElement.appendChild(el);
    }
  });
  renderCustomizeList();
}

function toggleCollapse(secKey, ev) {
  if (ev && ev.target.tagName === 'BUTTON') return;
  ensureUIPrefs();
  const idx = cfg.ui_prefs.collapsed_sections.indexOf(secKey);
  if (idx >= 0) cfg.ui_prefs.collapsed_sections.splice(idx, 1);
  else cfg.ui_prefs.collapsed_sections.push(secKey);
  applyUIPrefs();
}

function renderCustomizeList() {
  if (!cfg) return;
  ensureUIPrefs();
  const hidden = new Set(cfg.ui_prefs.hidden_sections);
  document.getElementById('customizeList').innerHTML = cfg.ui_prefs.section_order.map((k, i) => `
    <span class="pill" style="display:inline-flex;align-items:center;gap:5px;padding:4px 8px">
      <input type="checkbox" ${!hidden.has(k) ? 'checked' : ''} onchange="toggleSection('${k}',this.checked)" style="width:auto" />
      <span>${SEC_LABELS[k] || k}</span>
      <button onclick="moveSection(${i},-1)" style="padding:1px 5px;font-size:0.7rem">▲</button>
      <button onclick="moveSection(${i},1)" style="padding:1px 5px;font-size:0.7rem">▼</button>
    </span>
  `).join('');
}

function toggleSection(k, visible) {
  ensureUIPrefs();
  if (visible) cfg.ui_prefs.hidden_sections = cfg.ui_prefs.hidden_sections.filter(x => x !== k);
  else if (!cfg.ui_prefs.hidden_sections.includes(k)) cfg.ui_prefs.hidden_sections.push(k);
  applyUIPrefs();
}

function moveSection(idx, delta) {
  ensureUIPrefs();
  const arr = cfg.ui_prefs.section_order;
  const to = idx + delta;
  if (to < 0 || to >= arr.length) return;
  [arr[idx], arr[to]] = [arr[to], arr[idx]];
  applyUIPrefs();
}

function toggleHideSensor(id) {
  ensureUIPrefs();
  if (cfg.ui_prefs.hidden_sensors.includes(id)) {
    cfg.ui_prefs.hidden_sensors = cfg.ui_prefs.hidden_sensors.filter(x => x !== id);
  } else {
    cfg.ui_prefs.hidden_sensors.push(id);
  }
  renderLive();
}

async function addVM() {
  const name = document.getElementById('newVmName').value.trim();
  const os = document.getElementById('newVmOS').value;
  if (!name) return;
  await api('/api/v1/vms', { method: 'POST', body: JSON.stringify({ name, os, enabled: true }) });
  document.getElementById('newVmName').value = '';
  await connect();
}

async function toggleVM(name, os, enabled) {
  await api('/api/v1/vms', { method: 'POST', body: JSON.stringify({ name, os, enabled }) });
  await connect();
}

async function removeVM(name) {
  await api('/api/v1/vms/' + encodeURIComponent(name), { method: 'DELETE' });
  await connect();
}

async function copyAgentCmd() {
  const os = document.getElementById('newVmOS').value;
  const vmName = (document.getElementById('newVmName').value || '').trim();
  let url = window.location.origin, tok = '', fp = '', noAuth = !!authState?.no_auth;
  try {
    const net = await api('/api/v1/server');
    if (net.tls_enabled) {
      url = `https://${window.location.hostname}:${net.tls_addr.split(':').pop()}`;
      fp = net.fingerprint;
    }
    if (vmName && !noAuth) { // a token that only speaks for this VM
      tok = (await api(`/api/v1/vms/${encodeURIComponent(vmName)}/token`, { method: 'POST' })).token;
    } else {
      const res = await api('/api/v1/auth/agent-token');
      noAuth = !!res.no_auth;
      tok = res.auth_token || '';
    }
  } catch (e) { alert(e.message); return; }
  // The installer that matches this server's version.
  const ver = document.getElementById('verPill').textContent.trim();
  const rel = /^v\d+\.\d+\.\d+$/.test(ver) ? `download/${ver}` : 'latest/download';
  const base = `https://github.com/dasehe/PFC/releases/${rel}`;
  let cmd = '';
  if (os === 'windows') {
    const args = [`-ServerUrl "${url}"`];
    if (vmName) args.push(`-VmName "${vmName}"`);
    args.push(noAuth || !tok ? '-NoAuth' : `-Token "${tok}"`);
    if (fp) args.push(`-Fingerprint "${fp}"`);
    cmd = `irm ${base}/install-agent.ps1 -OutFile $env:TEMP\\pfc-install.ps1; & $env:TEMP\\pfc-install.ps1 ${args.join(' ')}`;
  } else {
    const parts = [`--server ${url}`];
    if (vmName) parts.push(`--vm ${vmName}`);
    if (!noAuth && tok) parts.push(`--token ${tok}`);
    if (fp) parts.push(`--fingerprint ${fp}`);
    cmd = `curl -fsSL ${base}/install-agent.sh | bash -s -- ${parts.join(' ')}`;
  }
  await navigator.clipboard?.writeText(cmd);
  // Clipboard access needs HTTPS in most browsers: always show the command too.
  prompt('Run this on the guest (copy it):', cmd);
}
