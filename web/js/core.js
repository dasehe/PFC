// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

let cfg = null, hw = null, statusData = null, pollTimer = null, wizard = null, authState = null, serverHost = '';
let showHiddenSensors = false, lastGPUKeys = '', lastCalDone = false, dismissedCalKey = '', dismissedIdentKey = '';

// Names come from guests and other users: swap markup characters for look-alikes
// before any of them reaches innerHTML or an inline handler.
const UNSAFE_CHARS = { '<': '\u2039', '>': '\u203a', '"': '\u201d', "'": '\u2019', '`': '\u2019', '&': '\uff06', '\\': '\uff3c' };
function scrub(v) {
  if (typeof v === 'string') return v.replace(/[<>"'`&\\]/g, c => UNSAFE_CHARS[c]);
  if (Array.isArray(v)) return v.map(scrub);
  if (v && typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([k, x]) => [scrub(k), scrub(x)]));
  return v;
}
function normUrl(u) { return (u || '').trim().replace(/\/+$/, ''); }
function getSavedServers() {
  try { return JSON.parse(localStorage.getItem('pfc_servers') || '[]'); } catch { return []; }
}
function setSavedServers(list) { localStorage.setItem('pfc_servers', JSON.stringify(list)); }
function getDefaultServerUrl() { return localStorage.getItem('pfc_default_server') || ''; }
function setDefaultServerUrl(u) {
  if (u) localStorage.setItem('pfc_default_server', normUrl(u));
  else localStorage.removeItem('pfc_default_server');
}
function currentServerLabel() {
  const origin = normUrl(window.location.origin);
  const found = getSavedServers().find(s => normUrl(s.url) === origin);
  return (found && found.name) || serverHost || window.location.hostname || 'server';
}
function ensureCurrentServerSaved(host) {
  const origin = normUrl(window.location.origin);
  const list = getSavedServers();
  if (!list.some(s => normUrl(s.url) === origin)) {
    list.push({ name: host || window.location.hostname, url: origin });
    setSavedServers(list);
  }
  if (!getDefaultServerUrl()) setDefaultServerUrl(origin);
  renderServerSwitcher();
}
function renderServerSwitcher() {
  const sel = document.getElementById('serverSwitch');
  if (authState && !isAdmin()) { sel.style.display = 'none'; return; }
  const list = getSavedServers();
  const def = normUrl(getDefaultServerUrl());
  const origin = normUrl(window.location.origin);
  if (list.length > 1) {
    sel.style.display = 'inline-block';
    sel.innerHTML = list.map(s => {
      const u = normUrl(s.url);
      const star = u === def ? '★ ' : '';
      return `<option value="${u}" ${u === origin ? 'selected' : ''}>${star}${s.name} (${u.replace(/^https?:\/\//,'')})</option>`;
    }).join('');
  } else {
    sel.style.display = 'none';
  }
}
function switchSavedServer(url) {
  const u = normUrl(url);
  if (u && u !== normUrl(window.location.origin)) window.location.href = u;
}
function openServersModal() {
  document.getElementById('srvErr').style.display = 'none';
  renderSavedServersList();
  document.getElementById('serversModal').style.display = 'flex';
}
function closeServersModal() {
  document.getElementById('serversModal').style.display = 'none';
}
function renderSavedServersList() {
  const el = document.getElementById('savedServersList');
  const list = getSavedServers();
  const def = normUrl(getDefaultServerUrl());
  const origin = normUrl(window.location.origin);
  if (!list.length) { el.innerHTML = '<span class="hint">No servers saved.</span>'; return; }
  el.innerHTML = list.map((s, idx) => {
    const u = normUrl(s.url);
    const isDef = u === def;
    const isCur = u === origin;
    return `<div style="display:flex;align-items:center;justify-content:space-between;gap:8px;padding:6px 8px;background:#0d1117;border:1px solid ${isCur ? 'var(--accent)' : 'var(--border)'};border-radius:6px">
      <div style="min-width:0">
        <div style="font-size:0.84rem"><b>${s.name}</b> ${isDef ? '<span class="pill ok" style="font-size:0.65rem">Default</span>' : ''} ${isCur ? '<span class="pill" style="font-size:0.65rem">Current</span>' : ''}</div>
        <div class="hint" style="font-size:0.72rem;word-break:break-all">${u}</div>
      </div>
      <div style="display:flex;gap:4px;flex-shrink:0">
        ${isCur ? '' : `<button onclick="switchSavedServer('${u}')" style="font-size:0.72rem;padding:3px 6px">Connect</button>`}
        ${isDef ? '' : `<button onclick="makeServerDefault('${u}')" style="font-size:0.72rem;padding:3px 6px">Set Default</button>`}
        ${isCur ? '' : `<button onclick="removeSavedServer(${idx})" style="font-size:0.72rem;padding:3px 6px;color:var(--red)">×</button>`}
      </div>
    </div>`;
  }).join('');
}
function addServer(openNow) {
  const name = document.getElementById('srvName').value.trim();
  let url = normUrl(document.getElementById('srvUrl').value);
  const isDef = document.getElementById('srvDefault').checked;
  const err = document.getElementById('srvErr');
  if (!url) { err.textContent = 'Enter a server URL (e.g. http://192.168.1.251:9876).'; err.style.display = 'block'; return; }
  if (!/^https?:\/\//i.test(url)) url = 'http://' + url;
  const list = getSavedServers();
  const idx = list.findIndex(s => normUrl(s.url) === url);
  const entry = { name: name || url.replace(/^https?:\/\//, ''), url };
  if (idx >= 0) list[idx] = entry; else list.push(entry);
  setSavedServers(list);
  if (isDef || !getDefaultServerUrl()) setDefaultServerUrl(url);
  document.getElementById('srvName').value = '';
  document.getElementById('srvUrl').value = '';
  document.getElementById('srvDefault').checked = false;
  err.style.display = 'none';
  renderServerSwitcher();
  renderSavedServersList();
  if (openNow && url !== normUrl(window.location.origin)) window.location.href = url;
}
function makeServerDefault(url) {
  setDefaultServerUrl(url);
  renderServerSwitcher();
  renderSavedServersList();
}
function removeSavedServer(idx) {
  const list = getSavedServers();
  const removed = list.splice(idx, 1)[0];
  setSavedServers(list);
  if (removed && normUrl(removed.url) === normUrl(getDefaultServerUrl())) {
    setDefaultServerUrl(list[0]?.url || '');
  }
  renderServerSwitcher();
  renderSavedServersList();
}

const SEC_LABELS = {
  hostSensorsCard: 'Host Sensors', vmsCard: 'VM Sensors', gpusCard: 'GPUs', fansCard: 'Configured Fans',
  curveCard: 'Curve Editor', pwmCard: 'Discovered PWM', vmAdminCard: 'VM Management', layoutCard: 'Layout & Backup',
  securityCard: 'Security & Token', usersCard: 'Users & Permissions', updatesCard: 'Updates', autoSetupCard: 'Auto-Setup & Doctor'
};

function switchTab(name) {
  document.querySelectorAll('.tab-btn[data-tab]').forEach(b => b.classList.toggle('active', b.dataset.tab === name));
  document.querySelectorAll('.tab-view').forEach(v => v.classList.toggle('active', v.id === 'tab-' + name));
  if (name === 'about' && authState?.authenticated && !lastUpdateData) checkUpdate();
  if (name === 'history') loadHistory();
}

function switchCfgPage(sub) {
  document.querySelectorAll('.cfg-sub-btn').forEach(b => b.classList.toggle('active', b.dataset.sub === sub));
  document.querySelectorAll('.cfg-subpage').forEach(p => p.style.display = (p.id === 'cfg-page-' + sub) ? 'block' : 'none');
  if (sub === 'users' && isAdmin()) loadUsers();
  if (sub === 'notify') loadAlerts();
  if (sub === 'network' && isAdmin()) loadServerSettings();
}

function showLogin(show, defaultPwd = false) {
  const ov = document.getElementById('loginOverlay');
  ov.style.display = show ? 'flex' : 'none';
  document.getElementById('loginHint').style.display = (show && defaultPwd) ? 'block' : 'none';
  if (show) {
    if (pollTimer) { clearInterval(pollTimer); pollTimer = null; }
    document.getElementById('userGroup').style.display = 'none';
    document.getElementById('loginErr').style.display = 'none';
    setTimeout(() => document.getElementById('loginUser').focus(), 50);
  }
}

function isAdmin() { return authState?.role === 'admin'; }
function isGuest() { return authState?.role === 'guest'; }

function openMyAccountModal() {
  if (isGuest()) { showLogin(true, authState?.default_password); return; }
  document.getElementById('myAcctUser').textContent = authState?.user || '';
  document.getElementById('myAcctRole').textContent = authState?.role || '';
  document.getElementById('myCurPass').value = '';
  document.getElementById('myNewPass').value = '';
  document.getElementById('myNewPass2').value = '';
  document.getElementById('myAcctMsg').textContent = '';
  document.getElementById('myAccountModal').style.display = 'flex';
}
function closeMyAccountModal() {
  document.getElementById('myAccountModal').style.display = 'none';
}
async function changeOwnPassword(e) {
  e.preventDefault();
  const msg = document.getElementById('myAcctMsg');
  const cur = document.getElementById('myCurPass').value;
  const np = document.getElementById('myNewPass').value;
  const np2 = document.getElementById('myNewPass2').value;
  if (np !== np2) {
    msg.style.color = 'var(--red)';
    msg.textContent = 'New passwords do not match.';
    return;
  }
  try {
    const res = await api('/api/v1/auth/password', {
      method: 'PUT',
      body: JSON.stringify({ current_password: cur, new_password: np })
    });
    authState.default_password = res.default_password;
    applyAuthUI();
    msg.style.color = 'var(--green)';
    msg.textContent = 'Password updated.';
    setTimeout(closeMyAccountModal, 900);
  } catch (err) {
    msg.style.color = 'var(--red)';
    msg.textContent = err.message;
  }
}

async function loadUsers() {
  if (!isAdmin()) return;
  const el = document.getElementById('usersList');
  try {
    const users = await api('/api/v1/auth/users');
    el.innerHTML = users.map(u => `
      <div style="display:flex;align-items:center;justify-content:space-between;gap:6px;padding:6px 8px;background:#0d1117;border:1px solid var(--border);border-radius:6px">
        <span style="font-size:0.84rem"><b>${u.username}</b></span>
        <div style="display:flex;gap:4px;align-items:center">
          <select onchange="updateUserRole('${u.username}', this.value)" style="font-size:0.75rem;padding:2px 4px">
            <option value="user" ${u.role === 'user' ? 'selected' : ''}>user</option>
            <option value="admin" ${u.role === 'admin' ? 'selected' : ''}>admin</option>
          </select>
          <button onclick="resetUserPassword('${u.username}')" style="font-size:0.72rem;padding:2px 6px">Reset Pass</button>
          <button onclick="deleteUser('${u.username}')" style="font-size:0.72rem;padding:2px 6px;color:var(--red)">×</button>
        </div>
      </div>
    `).join('');
  } catch (err) {
    el.innerHTML = `<span class="hint" style="color:var(--red)">${err.message}</span>`;
  }
}
async function createUser() {
  const msg = document.getElementById('usersMsg');
  const username = document.getElementById('newUserName').value.trim();
  const password = document.getElementById('newUserPass').value;
  const role = document.getElementById('newUserRole').value;
  try {
    await api('/api/v1/auth/users', { method: 'POST', body: JSON.stringify({ username, password, role }) });
    document.getElementById('newUserName').value = '';
    document.getElementById('newUserPass').value = '';
    msg.style.color = 'var(--green)';
    msg.textContent = `User "${username}" created.`;
    loadUsers();
  } catch (err) {
    msg.style.color = 'var(--red)';
    msg.textContent = err.message;
  }
}
async function updateUserRole(username, role) {
  const msg = document.getElementById('usersMsg');
  try {
    await api('/api/v1/auth/users/' + encodeURIComponent(username), { method: 'PUT', body: JSON.stringify({ role }) });
    msg.style.color = 'var(--green)';
    msg.textContent = `Role updated for "${username}".`;
    loadUsers();
  } catch (err) {
    msg.style.color = 'var(--red)';
    msg.textContent = err.message;
    loadUsers();
    checkPreservedFields();
  }
}
