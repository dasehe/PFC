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

async function load() {
  [cfg, hw, status] = await Promise.all([api('/api/v1/config'), api('/api/v1/hardware'), api('/api/v1/status')]);
  cfg.fans ||= [];
  cfg.curves ||= [];
  cfg.ui_prefs ||= {};
  cfg.ui_prefs.hidden_sensors ||= [];
  cfg.ui_prefs.sensor_aliases ||= {};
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
    return attempt(async () => { await api('/api/v1/mode', { mode: mode.dataset.mode }); await load(); });
  }
  const preset = e.target.closest('#presetSwitch button');
  if (preset) {
    const name = preset.dataset.preset === status.preset ? null : preset.dataset.preset;
    if (name === pendingPreset) return;
    if (dirty) return toast('Save or discard your changes first', true);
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
}

function showSub(name) {
  document.querySelectorAll('#subnav button').forEach(b => b.classList.toggle('active', b.dataset.sub === name));
  document.querySelectorAll('.sub').forEach(t => t.classList.toggle('active', t.id === 'sub-' + name));
  const loaders = { notify: loadAlerts, access: loadAccess, network: loadNetwork, vms: renderVMs };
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
