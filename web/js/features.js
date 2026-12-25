// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// History, alerts, presets, network settings and embedding in other panels.

// A panel that embeds PFC passes a token in the fragment: #token=...&embed=1.
// The fragment never reaches the server or its logs.
const embedParams = new URLSearchParams(location.hash.slice(1));
if (embedParams.get('token')) {
  const token = embedParams.get('token'), plain = window.fetch.bind(window);
  window.fetch = (path, opts = {}) => plain(path, typeof path === 'string' && path.startsWith('/')
    ? { ...opts, headers: { ...(opts.headers || {}), Authorization: 'Bearer ' + token } } : opts);
  history.replaceState(null, '', location.pathname + location.search);
}
function applyEmbed() {
  if (!embedParams.get('embed')) return;
  ['connectSrvBtn', 'userGroup', 'serverSwitch'].forEach(id => {
    const el = document.getElementById(id);
    if (el) el.style.display = 'none';
  });
}

async function applyPreset(name) {
  if (!confirm(`Apply the ${name} behaviour? Every enabled fan goes back to the automatic curves.`)) return;
  try {
    await api('/api/v1/preset', { method: 'POST', body: JSON.stringify({ name }) });
    await connect();
  } catch (e) { alert(e.message); }
}

function renderPresetBar() {
  const show = cfg && isAdmin() && cfg.mode !== 'bios' && cfg.fans.length;
  document.getElementById('presetBar').style.display = show ? 'block' : 'none';
  document.querySelectorAll('.preset-btn').forEach(b => b.classList.toggle('primary', b.dataset.preset === cfg?.preset));
}

async function pollAlerts() {
  renderPresetBar();
  if (!authState?.authenticated) return;
  try {
    const a = await api('/api/v1/alerts');
    const banner = document.getElementById('alertBanner');
    const open = a.events.filter(e => !e.resolved && a.active.includes(e.key));
    const seen = new Set();
    const lines = open.filter(e => !seen.has(e.key) && seen.add(e.key)).map(e => `<div>⚠ ${e.message}</div>`);
    banner.style.display = lines.length ? 'block' : 'none';
    banner.innerHTML = lines.join('');
  } catch {}
}
setInterval(pollAlerts, 5000);
setTimeout(pollAlerts, 1500);

async function loadAlerts() {
  const a = await api('/api/v1/alerts');
  if (a.settings) {
    document.getElementById('ntfyURL').value = a.settings.ntfy_url || '';
    document.getElementById('hookURL').value = a.settings.webhook_url || '';
  }
  if (a.last_error) document.getElementById('alertMsg').textContent = 'Last delivery failed: ' + a.last_error;
  document.getElementById('alertList').innerHTML = a.events.map(e =>
    `<div>${new Date(e.time).toLocaleString()} · ${e.resolved ? '✓' : '⚠'} ${e.message}</div>`).join('') || 'None.';
}
async function saveAlerts() {
  const msg = document.getElementById('alertMsg');
  try {
    await api('/api/v1/alerts/settings', { method: 'PUT', body: JSON.stringify({
      ntfy_url: document.getElementById('ntfyURL').value.trim(), webhook_url: document.getElementById('hookURL').value.trim() }) });
    msg.textContent = 'Saved.';
  } catch (e) { msg.textContent = e.message; }
}
async function testAlerts() {
  const msg = document.getElementById('alertMsg');
  msg.textContent = 'Sending...';
  try { await api('/api/v1/alerts/test', { method: 'POST' }); msg.textContent = 'Test sent.'; }
  catch (e) { msg.textContent = e.message; }
}

async function loadServerSettings() {
  const s = await api('/api/v1/server');
  document.getElementById('tlsOn').checked = s.tls_enabled;
  document.getElementById('tlsOnly').checked = s.https_only;
  document.getElementById('sharedOff').checked = s.shared_agent_token_disabled;
  document.getElementById('frameList').value = s.frame_ancestors.join('\n');
  document.getElementById('corsList').value = s.cors_origins.join('\n');
  document.getElementById('tlsInfo').textContent = s.tls_enabled ? `Certificate SHA-256: ${s.fingerprint}` : '';
  await loadTokens();
}
// Kept apart so that creating a token does not discard unsaved settings.
async function loadTokens() {
  const tokens = await api('/api/v1/auth/tokens');
  const list = document.getElementById('tokenList');
  list.innerHTML = tokens.map((t, i) => `<div class="sensor-row"><span>${t.name} <small class="hint">(${t.role === 'admin' ? 'administrator' : 'read only'})</small></span><button data-i="${i}" style="color:var(--red)">×</button></div>`).join('') || '<span class="hint">No tokens.</span>';
  list.querySelectorAll('button').forEach(b => b.onclick = () => deleteToken(tokens[+b.dataset.i].name));
}
async function saveServerSettings() {
  const lines = id => document.getElementById(id).value.split('\n').map(s => s.trim().replace(/\/+$/, '')).filter(Boolean);
  const msg = document.getElementById('netMsg');
  try {
    const res = await api('/api/v1/server', { method: 'PUT', body: JSON.stringify({
      tls_enabled: document.getElementById('tlsOn').checked, https_only: document.getElementById('tlsOnly').checked,
      shared_agent_token_disabled: document.getElementById('sharedOff').checked,
      frame_ancestors: lines('frameList'), cors_origins: lines('corsList') }) });
    msg.textContent = res.restarting ? 'Saved. The server is restarting...' : 'Saved.';
    setTimeout(loadServerSettings, res.restarting ? 5000 : 100);
  } catch (e) { msg.textContent = e.message; }
}
async function createToken() {
  const shown = document.getElementById('tokenShown');
  try {
    const t = await api('/api/v1/auth/tokens', { method: 'POST', body: JSON.stringify({
      name: document.getElementById('tokenName').value, role: document.getElementById('tokenRole').value }) });
    shown.textContent = `Copy it now, it is not shown again: ${t.token}`;
    document.getElementById('tokenName').value = '';
    await loadTokens();
  } catch (e) { shown.textContent = e.message; }
}
async function deleteToken(name) {
  if (!confirm(`Revoke the token "${name}"?`)) return;
  await api('/api/v1/auth/tokens/' + encodeURIComponent(name), { method: 'DELETE' });
  loadTokens();
}

const CHART_COLORS = ['#2f81f7', '#3fb950', '#d29922', '#f85149', '#a371f7', '#39c5cf', '#db6d28', '#e85aad'];

function lineChart(samples, field) {
  const names = [...new Set(samples.flatMap(s => Object.keys(s[field] || {})))].sort();
  if (!samples.length || !names.length) return '<span class="hint">No data yet.</span>';
  const t0 = samples[0].t, span = Math.max(samples[samples.length - 1].t - t0, 1);
  const top = Math.max(1, ...samples.flatMap(s => Object.values(s[field] || {}))) * 1.1;
  const x = t => 40 + (t - t0) / span * 755, y = v => 170 - v / top * 160;
  let svg = '';
  for (const f of [0, 0.5, 1]) {
    svg += `<line x1="40" y1="${y(top * f)}" x2="795" y2="${y(top * f)}" stroke="#30363d"/><text x="2" y="${y(top * f) + 4}" fill="#8b949e" font-size="11">${Math.round(top * f)}</text>`;
  }
  names.forEach((n, i) => {
    const pts = samples.filter(s => s[field]?.[n] !== undefined).map(s => `${x(s.t).toFixed(1)},${y(s[field][n]).toFixed(1)}`).join(' ');
    svg += `<polyline fill="none" stroke="${CHART_COLORS[i % CHART_COLORS.length]}" stroke-width="1.5" points="${pts}"><title>${n}</title></polyline>`;
  });
  const fmt = t => new Date(t * 1000).toLocaleString([], span > 90000 ? { month: 'short', day: 'numeric' } : { hour: '2-digit', minute: '2-digit' });
  svg += `<text x="40" y="186" fill="#8b949e" font-size="11">${fmt(t0)}</text><text x="795" y="186" fill="#8b949e" font-size="11" text-anchor="end">${fmt(t0 + span)}</text>`;
  const last = n => [...samples].reverse().find(s => s[field]?.[n] !== undefined)[field][n];
  const legend = names.map((n, i) => `<span style="margin-right:12px;white-space:nowrap"><span style="color:${CHART_COLORS[i % CHART_COLORS.length]}">●</span> ${n}: ${Math.round(last(n))}</span>`).join('');
  return `<svg viewBox="0 0 800 190" style="width:100%">${svg}</svg><div class="hint">${legend}</div>`;
}

async function loadHistory() {
  if (!authState?.authenticated) return;
  const { samples } = await api('/api/v1/history?range=' + document.getElementById('histRange').value);
  document.getElementById('histTemps').innerHTML = lineChart(samples, 'temps');
  document.getElementById('histRPM').innerHTML = lineChart(samples, 'rpm');
}
setInterval(() => {
  if (document.getElementById('tab-history').classList.contains('active')) loadHistory();
}, 15000);
