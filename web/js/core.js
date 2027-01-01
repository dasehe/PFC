// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// State, API access, sign in, navigation and the refresh loop.
let cfg = null, hw = null, status = null, auth = null, version = '', dirty = false;
let pendingPreset = null; // behaviour chosen but not saved yet

const $ = id => document.getElementById(id);
const actions = {};

// Names come from guests and other users. The data is kept exactly as it is;
// it is escaped where it becomes HTML: every markup string is built with html``.
class Markup {
  constructor(text) { this.text = text; }
  toString() { return this.text; }
}
const ENTITIES = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;', '`': '&#96;' };
function escape(value) {
  if (value instanceof Markup) return value.text;
  if (Array.isArray(value)) return value.map(escape).join('');
  return String(value ?? '').replace(/[&<>"'`]/g, c => ENTITIES[c]);
}
function html(strings, ...values) {
  return new Markup(strings.reduce((out, part, i) => out + part + (i < values.length ? escape(values[i]) : ''), ''));
}

// A panel that embeds PFC passes a token in the fragment: #token=...&embed=1.
// The fragment never reaches the server or its logs.
const params = new URLSearchParams(location.hash.slice(1));
const embedToken = params.get('token');
if (params.get('embed')) document.body.classList.add('embed');
if (embedToken) history.replaceState(null, '', location.pathname);

async function request(path, opts = {}) {
  const headers = { 'Content-Type': 'application/json' };
  if (embedToken) headers.Authorization = 'Bearer ' + embedToken;
  return fetch(path, { credentials: 'same-origin', ...opts, headers });
}

async function api(path, body, method) {
  const opts = { method: method || (body === undefined ? 'GET' : 'POST') };
  if (body !== undefined) opts.body = typeof body === 'string' ? body : JSON.stringify(body);
  const res = await request(path, opts);
  if (res.status === 401) {
    showLogin(true);
    throw new Error('Sign in required');
  }
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || res.statusText);
  return data;
}

const isAdmin = () => auth?.role === 'admin';

function toast(message, bad) {
  const t = $('toast');
  t.textContent = message;
  t.style.borderColor = bad ? 'var(--bad)' : '';
  t.hidden = false;
  clearTimeout(t.timer);
  t.timer = setTimeout(() => { t.hidden = true; }, bad ? 6000 : 2500);
}

// Run an action and show what went wrong.
async function attempt(fn, done) {
  try {
    await fn();
    if (done) toast(done);
  } catch (e) {
    toast(e.message, true);
  }
}

function markDirty() {
  dirty = true;
  $('saveBar').hidden = false;
}

// Writes markup only when it changed: what is refreshed every few seconds must
// not lose the scroll position, the focus or a choice half made.
function paint(box, markup) {
  const text = String(markup);
  if (box.dataset.shown === text) return false;
  box.innerHTML = text;
  box.dataset.shown = text;
  return true;
}

// ---- short explanations: anything with data-help gets a "?" that shows it.
function addHelp() {
  document.querySelectorAll('[data-help]:not([data-helped])').forEach(el => {
    el.dataset.helped = '1';
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'help';
    b.textContent = '?';
    b.setAttribute('aria-label', 'What is this?');
    el.append(' ', b);
  });
}
new MutationObserver(addHelp).observe(document.body, { childList: true, subtree: true });
addHelp();
document.addEventListener('click', e => {
  const tip = $('helpTip'), b = e.target.closest?.('button.help');
  if (!b) return (tip.hidden = true);
  e.preventDefault(); // a "?" inside a label must not tick its box
  e.stopPropagation();
  const text = b.parentElement.dataset.help;
  if (!tip.hidden && tip.textContent === text) return (tip.hidden = true);
  tip.textContent = text;
  tip.hidden = false;
  const r = b.getBoundingClientRect();
  tip.style.left = Math.max(8, Math.min(r.left, innerWidth - tip.offsetWidth - 8)) + 'px';
  tip.style.top = (r.bottom + tip.offsetHeight + 12 > innerHeight ? r.top - tip.offsetHeight - 6 : r.bottom + 6) + 'px';
}, true);

// ---- line charts: drawn at their real size so the numbers stay readable, and
// pointing at them (or touching them) tells the value there.
const charts = new WeakMap();
let pointer = null;

function niceTop(v) {
  const step = 10 ** Math.floor(Math.log10(Math.max(v, 1)));
  return [1, 2, 2.5, 3, 4, 5, 6, 8, 10].map(m => m * step).find(n => n >= v);
}

// series: [{name, color, points: [[x, y]]}]; label and when name an x value.
// A series with right: true has its own scale and unit on the right side.
function drawChart(box, series, { x0, x1, height, unit, label, when, extra = '', max = 0 }) {
  const second = series.find(s => s.right && s.points.length);
  const w = Math.max(220, box.clientWidth || 320), left = 38, right = second ? 34 : 8, bottom = height - 18;
  const top = max || niceTop(Math.max(1, ...series.filter(s => !s.right).flatMap(s => s.points.map(p => p[1]))) * 1.05);
  // The right scale spans only what was read, or a few degrees would look flat.
  const values = second ? second.points.map(p => p[1]) : [0];
  const low = Math.floor((Math.min(...values) - 3) / 5) * 5, high = Math.max(low + 10, Math.ceil((Math.max(...values) + 3) / 5) * 5);
  const X = x => left + (x - x0) / Math.max(x1 - x0, 1) * (w - left - right);
  const Y = y => bottom - y / top * (bottom - 8);
  const Y2 = y => bottom - (y - low) / (high - low) * (bottom - 8);
  const yOf = s => (s.right ? Y2 : Y);
  const scale = second ? [0, .5, 1].map(f => html`<text x="${w - right + 4}" y="${Y2(low + (high - low) * f) + 4}" style="fill:${second.color}">${Math.round(low + (high - low) * f)}°</text>`) : [];
  const grid = [0, .5, 1].map(f => html`<line x1="${left}" x2="${w - right}" y1="${Y(top * f)}" y2="${Y(top * f)}" stroke="var(--line)"/><text x="${left - 4}" y="${Y(top * f) + 4}" text-anchor="end">${Math.round(top * f)}</text>`);
  const lines = series.map(s => html`<polyline fill="none" stroke="${s.color}" stroke-width="1.5" stroke-dasharray="${s.dashed ? '6 4' : 'none'}" points="${s.points.map(p => `${X(p[0]).toFixed(1)},${yOf(s)(p[1]).toFixed(1)}`).join(' ')}"><title>${s.name}</title></polyline>`);
  const times = [[x0, 'start'], [(x0 + x1) / 2, 'middle'], [x1, 'end']].map(([x, anchor]) => html`<text x="${X(x)}" y="${height - 4}" text-anchor="${anchor}">${when(x)}</text>`);
  box.innerHTML = `<svg class="chart" height="${height}" viewBox="0 0 ${w} ${height}">${grid.join('')}${scale.join('')}${times.join('')}${lines.join('')}<g class="cursor"></g></svg>` + extra;
  charts.set(box, { series, x0, x1, X, yOf, w, bottom, unit, label, options: { x0, x1, height, unit, label, when, extra, max } });
  chartSizes.observe(box);
  if (pointer) pointAt(...pointer);
}

// A chart drawn while hidden, or before the window changed, is drawn again at
// the width it now has.
const chartSizes = new ResizeObserver(entries => {
  for (const { target } of entries) {
    const c = charts.get(target), width = target.clientWidth;
    if (c && width && target.querySelector('svg.chart') && Math.abs(Math.max(220, width) - c.w) > 2) requestAnimationFrame(() => drawChart(target, c.series, c.options));
  }
});

function pointAt(cx, cy) {
  const tip = $('chartTip'), svg = document.elementFromPoint(cx, cy)?.closest('svg.chart');
  const data = svg && charts.get(svg.parentElement);
  document.querySelectorAll('svg.chart .cursor').forEach(g => { g.innerHTML = ''; });
  if (!data) return (tip.hidden = true);
  const r = svg.getBoundingClientRect();
  const vx = (cx - r.left) * data.w / r.width;
  const near = (points, px) => points.reduce((a, b) => Math.abs(px(b[0])) < Math.abs(px(a[0])) ? b : a);
  const all = data.series.flatMap(s => s.points);
  if (!all.length) return (tip.hidden = true);
  const x = near(all, v => data.X(v) - vx)[0];
  const rows = data.series.filter(s => s.points.length).map(s => ({ ...s, p: near(s.points, v => v - x) }));
  svg.querySelector('.cursor').innerHTML = html`<line x1="${data.X(x)}" x2="${data.X(x)}" y1="8" y2="${data.bottom}" stroke="var(--muted)" stroke-dasharray="3 3"/>${rows.map(s => html`<circle cx="${data.X(s.p[0])}" cy="${data.yOf(s)(s.p[1])}" r="3.5" fill="${s.color}"/>`)}`;
  tip.innerHTML = html`<div class="muted">${data.label(x)}</div>${rows.map(s => html`<div><span data-color="${s.color}">●</span> ${s.name} <b>${Math.round(s.p[1])}${s.unit || data.unit}</b></div>`)}`;
  tip.querySelectorAll('[data-color]').forEach(el => { el.style.color = el.dataset.color; });
  tip.hidden = false;
  tip.style.left = Math.max(8, Math.min(cx + 14, innerWidth - tip.offsetWidth - 8)) + 'px';
  tip.style.top = (cy - tip.offsetHeight - 14 < 8 ? cy + 18 : cy - tip.offsetHeight - 14) + 'px';
}

for (const type of ['pointermove', 'pointerdown']) {
  document.addEventListener(type, e => { pointer = [e.clientX, e.clientY]; pointAt(...pointer); });
}
const forget = () => { pointer = null; $('chartTip').hidden = true; document.querySelectorAll('svg.chart .cursor').forEach(g => { g.innerHTML = ''; }); };
document.documentElement.addEventListener('mouseleave', forget);
addEventListener('scroll', forget, { passive: true });

// What decides how fans react: a change here leaves the behaviour in use.
let loadedRegulation = '';
const regulation = () => JSON.stringify([cfg.fans.map(f => [f.id, f.mode || 'curve', f.curve_id, f.manual_pwm]), cfg.curves]);

// While a session is recorded nothing that affects the cooling can change:
// the server refuses it and the page says why.
let recording = '';
function locked() {
  if (recording) toast(`"${recording}" is being recorded: stop the session before changing anything`, true);
  return Boolean(recording);
}
async function checkRecording() {
  const active = (await api('/api/v1/sessions')).sessions.find(s => s.active);
  recording = active?.name || '';
  document.body.classList.toggle('recording', Boolean(active));
  $('recBadge').hidden = !active;
  $('recBadge').textContent = active ? `● Recording ${active.name}` : '';
  $('lockBanner').hidden = !active || !isAdmin();
  $('lockText').textContent = active ? `"${active.name}" is being recorded: changes are locked until you stop it.` : '';
}
// Clicks on a locked control explain themselves instead of doing nothing.
document.addEventListener('click', e => {
  if (recording && e.target.closest('.lockable, #modeSwitch, #presetSwitch')) {
    e.stopPropagation();
    e.preventDefault();
    locked();
  }
}, true);
setInterval(() => { if (cfg && $('login').hidden && !document.hidden) checkRecording().catch(() => {}); }, 4000);

async function load() {
  [cfg, hw, status] = await Promise.all([api('/api/v1/config'), api('/api/v1/hardware'), api('/api/v1/status')]);
  cfg.fans ||= [];
  cfg.curves ||= [];
  cfg.ui_prefs ||= {};
  cfg.ui_prefs.hidden_sensors ||= [];
  cfg.ui_prefs.sensor_aliases ||= {};
  loadedRegulation = regulation();
  dirty = false;
  pendingPreset = null;
  $('saveBar').hidden = true;
  renderAll();
}

function renderAll() {
  renderOverview();
  renderCooling();
  renderVMs();
  updateLive();
}

async function connect() {
  try {
    const health = await (await request('/api/v1/health')).json();
    version = health.version || '';
    $('hostName').textContent = health.host || location.hostname;
    $('version').textContent = version;
    if (version.includes('-')) $('channel').value = 'dev'; // a preview looks at previews
    auth = await (await request('/api/v1/auth/status')).json();
    if (!auth.authenticated) return showLogin(true);
    showLogin(false);
    applyRole();
    await load();
    resumeWizard().catch(() => {});
    checkRecording().catch(() => {});
    if (isAdmin()) checkUpdate().catch(() => {}); // offline is fine
  } catch (e) {
    $('health').textContent = 'No connection';
    $('health').className = 'badge bad';
  }
}

function applyRole() {
  document.body.classList.toggle('viewer', !isAdmin());
  const guest = auth.role === 'guest';
  $('userName').textContent = auth.user || '';
  $('userName').hidden = $('logoutBtn').hidden = guest;
  $('signinBtn').hidden = !guest;
}

function showLogin(show) {
  $('login').hidden = !show;
  $('loginHint').hidden = !auth?.default_password;
  if (show) $('loginUser').focus();
}

$('loginForm').addEventListener('submit', async e => {
  e.preventDefault();
  $('loginErr').textContent = '';
  const res = await request('/api/v1/auth/login', { method: 'POST', body: JSON.stringify({ username: $('loginUser').value, password: $('loginPass').value }) });
  if (!res.ok) {
    $('loginErr').textContent = (await res.json().catch(() => ({}))).error || 'Sign in failed';
    return;
  }
  $('loginPass').value = '';
  await connect();
});

$('accountForm').addEventListener('submit', async e => {
  e.preventDefault();
  if ($('pass1').value !== $('pass2').value) {
    $('accountErr').textContent = 'The new passwords differ';
    return;
  }
  try {
    const res = await api('/api/v1/auth/password', { current_password: $('curPass').value, new_password: $('pass1').value }, 'PUT');
    auth.default_password = res.default_password;
    showDriverWarning();
    $('account').hidden = true;
    $('accountForm').reset();
    toast('Password changed');
  } catch (err) {
    $('accountErr').textContent = err.message;
  }
});

actions.account = () => { if (auth.role !== 'guest') $('account').hidden = false; };
actions.closeAccount = () => { $('account').hidden = true; };
actions.signin = () => showLogin(true);
actions.logout = async () => {
  await request('/api/v1/auth/logout', { method: 'POST' });
  location.reload();
};
actions.discard = () => attempt(load);
actions.save = () => attempt(async () => {
  if (dirty) await api('/api/v1/config', cfg, 'PUT');
  // After the edits: the behaviour chosen explicitly has the last word.
  if (pendingPreset) await api('/api/v1/preset', { name: pendingPreset });
  await load();
}, 'Saved');

document.addEventListener('click', e => {
  const act = e.target.closest('[data-act]');
  if (act && actions[act.dataset.act]) return actions[act.dataset.act](act);
  const tab = e.target.closest('#nav button');
  if (tab) return showTab(tab.dataset.tab);
  const sub = e.target.closest('#subnav button');
  if (sub) return showSub(sub.dataset.sub);
  const mode = e.target.closest('#modeSwitch button');
  if (mode && mode.dataset.mode !== cfg.mode) {
    if (locked()) return;
    return attempt(async () => { await api('/api/v1/mode', { mode: mode.dataset.mode }); await load(); });
  }
  const preset = e.target.closest('#presetSwitch button');
  if (preset) {
    const name = preset.dataset.preset === status.preset ? null : preset.dataset.preset;
    if (name === pendingPreset) return;
    if (dirty) return toast('Save or discard your changes first', true);
    if (locked()) return;
    pendingPreset = name;
    $('saveBar').hidden = !name;
    updateLive();
  }
});

function showTab(name) {
  // Mode and behaviour belong to the overview; the health badge stays everywhere.
  $('controlBar').classList.toggle('compact', name !== 'overview');
  document.querySelectorAll('#nav button').forEach(b => b.classList.toggle('active', b.dataset.tab === name));
  document.querySelectorAll('.tab').forEach(t => t.classList.toggle('active', t.id === 'tab-' + name));
  if (name === 'history') loadHistory();
  if (name === 'sessions') attempt(loadSessions);
}

function showSub(name) {
  document.querySelectorAll('#subnav button').forEach(b => b.classList.toggle('active', b.dataset.sub === name));
  document.querySelectorAll('.sub').forEach(t => t.classList.toggle('active', t.id === 'sub-' + name));
  const loaders = { hardware: renderHeaders, advanced: watchCleaning, notify: loadAlerts, access: loadAccess, network: loadNetwork, vms: renderVMs };
  if (loaders[name]) attempt(async () => loaders[name]());
}

async function tick() {
  if (!cfg || !$('login').hidden || document.hidden) return;
  try {
    const next = await api('/api/v1/status');
    // Another browser, the wizard or a calibration may have changed the setup.
    const changed = next.preset !== status.preset || next.mode !== status.mode ||
      (status.calibrate?.active && !next.calibrate?.active);
    status = next;
    if (changed && !dirty && !pendingPreset) await load();
    else updateLive();
  } catch {
    $('health').textContent = 'No connection';
    $('health').className = 'badge bad';
  }
}
