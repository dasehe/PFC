// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

async function resetUserPassword(username) {
  const password = prompt(`New password for "${username}":`);
  if (!password) return;
  const msg = document.getElementById('usersMsg');
  try {
    await api('/api/v1/auth/users/' + encodeURIComponent(username), { method: 'PUT', body: JSON.stringify({ password }) });
    msg.style.color = 'var(--green)';
    msg.textContent = `Password reset for "${username}".`;
  } catch (err) {
    msg.style.color = 'var(--red)';
    msg.textContent = err.message;
  }
}
async function deleteUser(username) {
  if (!confirm(`Delete user "${username}"?`)) return;
  const msg = document.getElementById('usersMsg');
  try {
    await api('/api/v1/auth/users/' + encodeURIComponent(username), { method: 'DELETE' });
    msg.style.color = 'var(--green)';
    msg.textContent = `User "${username}" deleted.`;
    loadUsers();
  } catch (err) {
    msg.style.color = 'var(--red)';
    msg.textContent = err.message;
  }
}

function applyAuthUI() {
  if (!authState) return;
  const admin = isAdmin();
  const guest = isGuest();
  document.getElementById('userGroup').style.display = authState.authenticated ? 'flex' : 'none';
  const badgeBtn = document.getElementById('userBadgeBtn');
  badgeBtn.textContent = guest ? 'Guest (Monitor)' : `${authState.user || 'user'} (${authState.role || 'user'})`;
  badgeBtn.disabled = guest;
  document.getElementById('guestSignInBtn').style.display = guest ? 'inline-block' : 'none';
  document.getElementById('logoutBtn').style.display = guest ? 'none' : 'inline-block';

  // Enforce read-only UI for non-admins (user / guest).
  document.getElementById('configTabBtn').style.display = admin ? 'inline-block' : 'none';
  document.getElementById('connectSrvBtn').style.display = admin ? 'inline-block' : 'none';
  document.getElementById('serverSwitch').style.display = (admin && getSavedServers().length > 1) ? 'inline-block' : 'none';
  document.getElementById('modeGroup').style.display = admin ? 'flex' : 'none';
  document.getElementById('profileGroup').style.display = admin ? 'flex' : 'none';
  const saveBtn = document.querySelector('.floating-save');
  if (saveBtn) saveBtn.style.display = admin ? 'block' : 'none';
  if (!admin && document.getElementById('tab-config').classList.contains('active')) {
    switchTab('monitor');
  }

  if (admin) {
    document.getElementById('secNoAuth').checked = !!authState.no_auth;
    document.getElementById('secGuestEnabled').checked = !!authState.guest_enabled;
    const badge = document.getElementById('secTokenBadge');
    if (authState.no_auth) {
      badge.textContent = 'No Token (Open)';
      badge.className = 'pill warn';
    } else {
      badge.textContent = 'Token Required';
      badge.className = 'pill ok';
    }
    document.getElementById('defaultPassWarn').style.display = authState.default_password ? 'block' : 'none';
    loadUsers();
    checkPreservedFields();
  }
}

async function checkPreservedFields() {
  const banner = document.getElementById('preservedBanner');
  if (!isAdmin() || !banner) return;
  try {
    const res = await api('/api/v1/backup/preserved');
    if (!res.exists || !(res.fields || []).length) {
      banner.style.display = 'none';
      return;
    }
    const nowSup = res.now_supported || [];
    const txt = document.getElementById('preservedListText');
    const applyBtn = document.getElementById('preservedApplyBtn');
    if (nowSup.length > 0) {
      txt.textContent = `This version now supports: ${nowSup.join(', ')}. Restore them?`;
      applyBtn.style.display = 'inline-block';
      banner.style.display = 'flex';
    } else {
      txt.textContent = `Kept safely for a newer version: ${res.fields.join(', ')}.`;
      applyBtn.style.display = 'none';
      banner.style.display = 'flex';
    }
  } catch {
    banner.style.display = 'none';
  }
}

async function applyPreservedFields() {
  try {
    const res = await api('/api/v1/backup/preserved/apply', { method: 'POST' });
    alert(`Restored: ${(res.applied || []).join(', ') || 'none'}`);
    await checkPreservedFields();
    await connect();
  } catch (err) { alert(err.message); }
}

async function discardPreservedFields() {
  if (!confirm('Permanently delete all preserved fields from the previous version?')) return;
  try {
    await api('/api/v1/backup/preserved', { method: 'DELETE' });
    document.getElementById('preservedBanner').style.display = 'none';
  } catch (err) { alert(err.message); }
}

async function downloadFullBackup() {
  const inc = document.getElementById('backupIncludeAuth')?.checked !== false;
  const msg = document.getElementById('backupMsg');
  try {
    const res = await fetch(`/api/v1/backup/export?include_auth=${inc ? 'true' : 'false'}`, { credentials: 'same-origin' });
    if (!res.ok) throw new Error(await res.text());
    const cd = res.headers.get('Content-Disposition') || '';
    const m = cd.match(/filename="([^"]+)"/);
    const fname = m ? m[1] : `pfc-backup-${new Date().toISOString().slice(0,10)}.json`;
    const blob = await res.blob();
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = fname;
    a.click();
    URL.revokeObjectURL(a.href);
    if (msg) { msg.style.color = 'var(--green)'; msg.textContent = `Downloaded ${fname}`; }
  } catch (err) {
    if (msg) { msg.style.color = 'var(--red)'; msg.textContent = err.message; }
  }
}

async function restoreFullBackup(input) {
  const file = input.files?.[0];
  if (!file) return;
  const msg = document.getElementById('backupMsg');
  try {
    const text = await file.text();
    const inspect = await api('/api/v1/backup/inspect', { method: 'POST', body: text });
    const unknown = inspect.unknown_fields || [];
    let prompt = `Restore backup from ${inspect.app_version || 'unknown version'} (schema v${inspect.schema_version || '?'}) onto ${inspect.current_version} (schema v${inspect.current_schema})?`;
    if (unknown.length > 0) {
      prompt += `\n\nThe following newer fields are not supported in this version and will be preserved safely in preserved_fields.json:\n- ${unknown.join('\n- ')}`;
    }
    if (inspect.includes_auth) {
      prompt += `\n\nThis backup includes users, roles & agent token settings.`;
    }
    if (!confirm(prompt)) return;
    const res = await api('/api/v1/backup/restore', { method: 'POST', body: text });
    if (msg) {
      msg.style.color = 'var(--green)';
      msg.textContent = `Backup restored.${(res.preserved_fields || []).length ? ' Preserved: ' + res.preserved_fields.join(', ') : ''}`;
    }
    await checkPreservedFields();
    await connect();
  } catch (err) {
    if (msg) { msg.style.color = 'var(--red)'; msg.textContent = 'Restore failed: ' + err.message; }
    else alert('Restore failed: ' + err.message);
  } finally {
    input.value = '';
  }
}

async function api(path, opts = {}) {
  const res = await fetch(path, {
    ...opts,
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json', ...(opts.headers || {}) }
  });
  if (res.status === 401) {
    showLogin(true, authState?.default_password);
    throw new Error('Authentication required');
  }
  if (!res.ok) throw new Error(await res.text());
  return scrub(await res.json());
}

async function submitLogin(e) {
  e.preventDefault();
  const errEl = document.getElementById('loginErr');
  errEl.style.display = 'none';
  const username = document.getElementById('loginUser').value.trim();
  const password = document.getElementById('loginPass').value;
  try {
    const res = await fetch('/api/v1/auth/login', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password })
    });
    if (!res.ok) {
      const msg = await res.json().catch(() => ({}));
      throw new Error(msg.error || 'Invalid credentials');
    }
    document.getElementById('loginPass').value = '';
    await connect();
  } catch (err) {
    errEl.textContent = err.message;
    errEl.style.display = 'block';
  }
}

async function logout() {
  await fetch('/api/v1/auth/logout', { method: 'POST', credentials: 'same-origin' });
  authState = await fetch('/api/v1/auth/status', { credentials: 'same-origin' }).then(r => r.json()).catch(() => null);
  showLogin(true, authState?.default_password);
  setPill('warn', 'Signed Out');
}

async function saveSecuritySettings() {
  const msg = document.getElementById('secMsg');
  msg.style.color = 'var(--muted)';
  const no_auth = document.getElementById('secNoAuth').checked;
  const guest_enabled = document.getElementById('secGuestEnabled').checked;
  try {
    const res = await api('/api/v1/auth/settings', { method: 'PUT', body: JSON.stringify({ no_auth, guest_enabled }) });
    authState = { ...authState, ...res };
    if (cfg?.server) {
      cfg.server.no_auth = res.no_auth;
      cfg.server.guest_enabled = res.guest_enabled;
    }
    applyAuthUI();
    msg.style.color = 'var(--green)';
    msg.textContent = 'Access settings saved.';
    if (res.auth_token) {
      const box = document.getElementById('secNewTokenBox');
      box.style.display = 'block';
      box.textContent = 'New Agent Token (copy now): ' + res.auth_token;
    }
  } catch (err) {
    msg.style.color = 'var(--red)';
    msg.textContent = err.message;
  }
}

async function regenerateAgentToken() {
  if (!confirm('Generate a new agent token? Existing VM agents using the old token will need to be updated.')) return;
  try {
    const res = await api('/api/v1/auth/settings', { method: 'PUT', body: JSON.stringify({ regenerate_token: true }) });
    authState = { ...authState, ...res };
    applyAuthUI();
    const box = document.getElementById('secNewTokenBox');
    box.style.display = 'block';
    box.textContent = 'New Agent Token (copy now): ' + (res.auth_token || '');
  } catch (err) {
    alert(err.message);
  }
}

async function connect() {
  try {
    const [health, st] = await Promise.all([
      fetch('/api/v1/health').then(r => r.json()),
      fetch('/api/v1/auth/status', { credentials: 'same-origin' }).then(r => r.json())
    ]);
    authState = st;
    if (health?.host) serverHost = health.host;
    ensureCurrentServerSaved(serverHost);
    if (health?.version) {
      document.getElementById('verPill').textContent = health.version;
      document.getElementById('aboutVer').textContent = health.version;
    }
    if (!st.authenticated) {
      showLogin(true, st.default_password);
      setPill('warn', 'Sign In · ' + currentServerLabel());
      return;
    }
    const [c, h, s] = await Promise.all([
      api('/api/v1/config'),
      api('/api/v1/hardware'),
      api('/api/v1/status')
    ]);
    cfg = c; hw = h; statusData = s;
    showLogin(false);
    applyAuthUI();
    applyEmbed();
    setPill('ok', 'Connected to ' + currentServerLabel());
    renderAll();
    if (pollTimer) clearInterval(pollTimer);
    pollTimer = setInterval(pollStatus, 2000);
  } catch (e) {
    setPill('crit', 'Auth / Conn Error');
  }
}

async function pollStatus() {
  try {
    statusData = await api('/api/v1/status');
    renderLive();
  } catch (e) {
    setPill('warn', 'Reconnecting...');
  }
}

function setPill(cls, text) {
  const p = document.getElementById('connPill');
  p.className = 'pill ' + cls;
  p.textContent = text;
}

async function changeMode() {
  const mode = document.getElementById('modeSelect').value;
  await api('/api/v1/mode', { method: 'POST', body: JSON.stringify({ mode }) });
  cfg.mode = mode;
  lastGPUKeys = '';
  renderProfiles();
  pollStatus();
}

async function activateProfile() {
  const id = document.getElementById('profileSelect').value;
  if (!id) return;
  await api('/api/v1/profiles/' + encodeURIComponent(id) + '/activate', { method: 'POST' });
  await connect();
}

async function saveProfileAs() {
  const name = prompt('Profile name (for current mode):');
  if (!name || !name.trim()) return;
  await api('/api/v1/config', { method: 'PUT', body: JSON.stringify(cfg) });
  await api('/api/v1/profiles', { method: 'POST', body: JSON.stringify({ name: name.trim() }) });
  await connect();
}

async function deleteProfile() {
  const id = document.getElementById('profileSelect').value;
  if (!id) return;
  await api('/api/v1/profiles/' + encodeURIComponent(id), { method: 'DELETE' });
  await connect();
}

async function saveConfig() {
  await api('/api/v1/config', { method: 'PUT', body: JSON.stringify(cfg) });
  setPill('ok', 'Config Saved');
  setTimeout(() => setPill('ok', 'Connected to ' + currentServerLabel()), 1500);
}
