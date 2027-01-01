// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Settings: hardware setup, curves, machines, notifications, access, network, backup.
let wizardTimer = null;

const lines = id => $(id).value.split('\n').map(s => s.trim().replace(/\/+$/, '')).filter(Boolean);

// ---- setup wizard and drivers
const setupButtons = busy => document.querySelectorAll('[data-act=openAIO]').forEach(b => { b.disabled = busy; });
actions.goSetup = () => { showTab('settings'); showSub('hardware'); };

function watchWizard() {
  $('progress').dataset.wizard = '1';
  $('aioReport').hidden = true;
  setupButtons(true);
  clearInterval(wizardTimer);
  wizardTimer = setInterval(() => pollWizard().catch(() => {}), 1500);
}

async function startWizard(options) {
  // Installing packages as root is refused while admin/admin works; the installer already did it.
  await api('/api/v1/autosetup/start', { install_drivers: !auth.default_password, calibrate: true, ...options });
  showTab('overview');
  watchWizard();
}

actions.factoryReset = () => {
  const word = prompt('This deletes users, fans, curves, profiles, virtual machines, tokens and history. The login returns to admin / admin and virtual machines must be installed again.\n\nType RESET to confirm:');
  if (word === null) return;
  attempt(async () => {
    await api('/api/v1/factory-reset', { confirm: word.trim() });
    localStorage.clear();
    location.reload();
  });
};

// ---- all-in-one: everything from scratch in one go
actions.openAIO = () => {
  if (dirty || pendingPreset) return toast('Save or discard your changes first', true);
  $('aioHelp').textContent = behaviours[$('aioPreset').value];
  $('aioWarn').hidden = !cfg.fans.length;
  $('aioStart').textContent = cfg.fans.length ? 'Overwrite and start' : 'Start';
  showDriverWarning();
  $('aio').hidden = false;
  attempt(listConnectors);
};

// ---- what each connector cools, asked before anything is measured
let biosBeforeSpin = false;
const connectorRef = f => `${f.driver}-pwm${f.pwm_channel}`;

async function listConnectors() {
  $('aioForm').reset();
  $('aioHelp').textContent = behaviours[$('aioPreset').value];
  hw = await api('/api/v1/hardware');
  const known = f => cfg.fans.find(c => c.driver === f.driver && c.device_path === f.device_path && c.pwm_channel === f.pwm_channel);
  if (cfg.fans.length) $('aioForm').aioLiquid.value = cfg.fans.some(c => c.kind === 'pump') ? 'yes' : 'no';
  $('aioHeaders').innerHTML = hw.fans.map((f, i) => ({ f, i, fan: known(f) })).filter(x => x.f.pwm_channel > 0 && !['nouveau', 'amdgpu'].includes(x.f.driver)).map(({ f, i, fan }) => html`<div>
    <span>${fan?.name || f.label || `Connector ${f.pwm_channel}`} <span class="muted">${f.rpm} RPM</span></span>
    <span class="row"><button type="button" data-act="spin" data-i="${i}">Spin</button>
    <select data-ref="${connectorRef(f)}">${option('fan', 'Chassis or other', fan?.kind || 'fan')}${option('cpu', 'CPU cooler', fan?.kind)}${option('pump', 'AIO pump', fan?.kind)}</select></span></div>`).join('');
}

actions.spin = b => attempt(async () => {
  const f = hw.fans[+b.dataset.i];
  if (cfg.mode === 'bios') { // nothing can be driven while the motherboard is in control
    biosBeforeSpin = true;
    await api('/api/v1/mode', { mode: 'auto' });
    cfg.mode = status.mode = 'auto';
  }
  await api('/api/v1/fans/identify', { driver: f.driver, device_path: f.device_path, pwm_channel: f.pwm_channel, test_pwm: 100, duration_s: 15 });
  b.textContent = 'Spinning…';
  setTimeout(() => { b.textContent = 'Spin'; }, 15000);
});

const stopSpinning = () => api('/api/v1/fans/identify', { stop: true });
$('aioPreset').addEventListener('change', e => { $('aioHelp').textContent = behaviours[e.target.value]; });

// Said wherever drivers could be installed, while the default password blocks it.
function showDriverWarning() {
  document.querySelectorAll('.driverWarn').forEach(p => { p.hidden = !auth?.default_password; });
}
actions.changePassword = () => { $('aio').hidden = true; actions.account(); };

actions.closeAIO = () => attempt(async () => {
  $('aio').hidden = true;
  await stopSpinning();
  if (biosBeforeSpin) await api('/api/v1/mode', { mode: 'bios' });
  biosBeforeSpin = false;
  await load();
});
actions.closeReport = () => { $('aioReport').hidden = true; };
actions.stopWizard = () => attempt(() => api('/api/v1/autosetup/stop', {}));
$('aioForm').addEventListener('submit', e => {
  e.preventDefault();
  const chosen = kind => [...$('aioHeaders').querySelectorAll('select')].filter(s => s.value === kind).map(s => s.dataset.ref);
  const liquid = $('aioForm').aioLiquid.value === 'yes';
  if (liquid && !chosen('pump').length) return toast('Say which connector is the pump: use Spin to find it', true);
  if (!liquid && chosen('pump').length) return toast('You said there is no liquid cooling, but one connector is marked as pump', true);
  $('aio').hidden = true;
  biosBeforeSpin = false;
  attempt(async () => {
    await stopSpinning();
    await startWizard({ recalibrate: true, reset_limits: true, preset: $('aioPreset').value, declared: true, pumps: chosen('pump'), cpu_fans: chosen('cpu') });
  });
});

async function pollWizard() {
  const st = await api('/api/v1/autosetup/status');
  const box = $('progress');
  box.hidden = false;
  const c = status.calibrate;
  const detail = st.active && c?.active ? html`<div class="muted">${c.current_pwm} % → ${c.current_rpm} RPM</div>` : '';
  box.innerHTML = html`<div class="row between"><strong>${st.message || 'Working…'}</strong><button data-act="stopWizard" class="danger">Stop</button></div>
    <div class="bar"><i style="width:${st.progress_pct || 0}%"></i></div>${detail}`;
  if (!st.active && st.done) {
    clearInterval(wizardTimer);
    delete box.dataset.wizard;
    box.hidden = true;
    setupButtons(false);
    await load();
    showReport(st);
    toast(st.error || st.message, !!st.error);
  }
}

function showReport(st) {
  const results = st.results || [];
  if (!results.length) return;
  $('aioReport').innerHTML = html`<div class="row between"><h2>${st.stopped ? 'Setup stopped' : 'Setup finished'}</h2><button data-act="closeReport">Close</button></div>
    <div class="list">${results.map(r => html`<div><span><b>${r.name}</b> <span class="muted">${kindName(r.kind)}</span></span><span class="${r.ok ? 'muted' : 'error'}">${r.detail}</span></div>`)}</div>`;
  $('aioReport').hidden = false;
}

// A wizard started before this page was loaded is followed too.
async function resumeWizard() {
  if (!isAdmin()) return;
  if ((await api('/api/v1/autosetup/status')).active) watchWizard();
  if ((await api('/api/v1/loadtest')).active) watchLoadTest();
  watchInfluence();
}

actions.diagnose = () => attempt(async () => {
  $('diagnosis').textContent = 'Checking…';
  const d = await api('/api/v1/autosetup/diagnose');
  $('diagnosis').innerHTML = html`<p>${d.board_vendor || ''} ${d.board_name || ''} · kernel ${d.kernel || '?'} · ${d.temp_count} temperatures · ${d.pwm_count} fan headers</p><p>${d.summary}</p>${
    (d.actions || []).map(a => html`<div class="row between"><span><b>${a.title}</b> ${a.description}</span><button data-act="driver" data-id="${a.id}">Install</button></div>`)}`;
});
actions.driver = b => {
  if (!confirm('Install this on the server? It may add packages and load a kernel module.')) return;
  b.disabled = true;
  attempt(async () => {
    await api('/api/v1/autosetup/install-driver', { action_id: b.dataset.id });
    await load();
    actions.diagnose();
  }, 'Installed');
};

// ---- headers not yet in use
function renderHeaders() {
  if (!$('sub-hardware').classList.contains('active') || !hw) return;
  const used = f => cfg.fans.some(c => c.driver === f.driver && c.device_path === f.device_path && c.pwm_channel === f.pwm_channel);
  const free = hw.fans.filter(f => f.pwm_channel > 0 && !used(f));
  const id = status.identify;
  paint($('headers'), free.map(f => {
    const running = id && id.driver === f.driver && id.device_path === f.device_path && id.pwm_channel === f.pwm_channel;
    const i = hw.fans.indexOf(f);
    return html`<div><span>${f.driver} · header ${f.pwm_channel} <span class="muted">${running ? id.current_rpm : f.rpm} RPM${running ? ' · testing' : ''}</span></span>
      <span class="row"><button data-act="identify" data-i="${i}">Test</button><button data-act="addFan" data-i="${i}">Add</button></span></div>`;
  }).join('') || '<div class="muted">Every header with a fan is in use.</div>');
}

actions.identify = b => {
  const f = hw.fans[+b.dataset.i];
  attempt(() => api('/api/v1/fans/identify', { driver: f.driver, device_path: f.device_path, pwm_channel: f.pwm_channel, test_pwm: 100, duration_s: 8 }));
};
actions.addFan = b => {
  const f = hw.fans[+b.dataset.i];
  cfg.fans.push({
    id: `${f.driver}-pwm${f.pwm_channel}`, name: f.label || `Fan ${f.pwm_channel}`, driver: f.driver, device_path: f.device_path,
    pwm_channel: f.pwm_channel, fan_channel: f.fan_channel, mode: 'curve', kind: 'fan', min_pwm: 20, max_pwm: 100,
    manual_pwm: 50, curve_id: cfg.curves[0]?.id || '', enabled: true,
  });
  markDirty();
  renderOverview();
  updateLive();
  renderHeaders();
};

// ---- dust blow-out
let cleanTimer = null;

actions.startCleaning = () => {
  if (dirty) return toast('Save or discard your changes first', true);
  if (!confirm('The fans go to full speed in bursts for about two minutes: it is loud. Continue?')) return;
  attempt(async () => { await api('/api/v1/cleaning', {}); watchCleaning(); });
};
actions.stopCleaning = () => attempt(() => api('/api/v1/cleaning', { stop: true }));

function watchCleaning() {
  clearInterval(cleanTimer);
  cleanTimer = setInterval(() => pollCleaning().catch(() => {}), 1000);
  pollCleaning().catch(() => {});
}

async function pollCleaning() {
  const c = await api('/api/v1/cleaning');
  $('cleanBtn').disabled = Boolean(c.active);
  tuning = Boolean(c.active);
  const hint = c.unknown_directions ? html`<p class="muted">No case fan says which way it blows, so all of them helped to expel. Set it under Case airflow for a better result.</p>` : '';
  if (c.active) {
    $('cleaning').innerHTML = html`<div class="row between"><span>${c.stage}</span><button data-act="stopCleaning" class="danger">Stop</button></div><div class="bar"><i style="width:${c.progress_pct || 0}%"></i></div>${hint}`;
    return;
  }
  clearInterval(cleanTimer);
  if (!c.done) return;
  $('cleaning').innerHTML = html`<p class="${c.error ? 'warnText' : 'muted'}">${c.error ? `Blow-out ${c.error}.` : 'Blow-out finished. The fans are back on their profile.'}</p>${hint}`;
}

// ---- which fan helps which temperature
let influenceTimer = null;

actions.influence = () => {
  if (dirty) return toast('Save or discard your changes first', true);
  const load = $('influenceLoad').checked;
  if (!confirm(`This takes about ${3 + cfg.fans.length * 4} minutes and changes the fan speeds.${load ? ' Every processor core will be busy, which slows down your virtual machines.' : ' Run your game or program now and keep it running.'} Continue?`)) return;
  attempt(async () => { await api('/api/v1/influence', { cpu_load: load }); watchInfluence(); });
};
actions.stopInfluence = () => attempt(() => api('/api/v1/influence', { stop: true }));

function watchInfluence() {
  clearInterval(influenceTimer);
  influenceTimer = setInterval(() => pollInfluence().catch(() => {}), 2000);
  pollInfluence().catch(() => {});
}

async function pollInfluence() {
  const x = await api('/api/v1/influence');
  $('influenceBtn').disabled = x.active;
  tuning = x.active;
  const temps = t => Object.entries(t || {}).map(([n, v]) => `${n} ${v.toFixed(1)} °C`).join(' · ');
  if (x.active) {
    $('influence').innerHTML = html`<div class="row between"><span>${x.stage}: <b>${temps(x.temps)}</b></span><button data-act="stopInfluence" class="danger">Stop</button></div><div class="bar"><i style="width:${x.progress_pct || 0}%"></i></div>`;
    return;
  }
  clearInterval(influenceTimer);
  if (!x.done) return;
  const names = [...new Set((x.effects || []).flatMap(e => Object.keys(e.change)))].sort();
  const useless = (x.effects || []).filter(e => !e.helps).map(e => e.name);
  $('influence').innerHTML = html`${x.error ? html`<p class="warnText">${x.error}</p>` : ''}
    ${x.effects ? html`<table class="plain"><thead><tr><td>Impact at full power</td>${names.map(n => html`<td>${n}</td>`)}</tr></thead><tbody>${x.effects.map(e => html`<tr><td>${e.name}${e.helps ? ' ✓' : ''}</td>${names.map(n => html`<td>${e.change[n] > 0 ? '+' : ''}${e.change[n]} °C</td>`)}</tr>`)}</tbody></table>
    <p class="muted">Below 0 means it cools. Temperatures move by themselves about ${names.map(n => `${x.noise?.[n] ?? 0} °C (${n})`).join(', ')}; smaller differences are not told apart, and ✓ marks the fans that did help.</p>
    ${useless.length ? html`<p><b>No measurable help from ${useless.join(', ')}: they can stay slow and quiet.</b></p>` : ''}` : ''}`;
}

// ---- case airflow: a drawing of the case and what each choice would do
const goalText = {
  '': ['Leave it alone', 'Fans follow their curves only.'],
  dust: ['Less dust', 'A little more air in than out, so dust stays at the filtered intakes.'],
  balanced: ['Balanced flow', 'As much air in as out.'],
  cooling: ['Better thermal flow', 'As much in as out, and case fans never below 45 % so air keeps crossing the case. Louder.'],
};

async function renderAirflow() {
  renderLayout();
  const { options } = await api('/api/v1/airflow');
  const word = { positive: 'positive', neutral: 'neutral', negative: 'negative' };
  $('airflowChoices').innerHTML = options.length ? html`${options.map(o => html`<label class="row choice"><input type="radio" name="airflowGoal" value="${o.goal}" ${(cfg.airflow_goal || '') === o.goal ? 'checked' : ''} />
    <span><b>${goalText[o.goal][0]}</b> <span class="muted">${goalText[o.goal][1]}</span><br><span class="muted">Now it would be: ${word[o.balance]} pressure · in ${o.in}, out ${o.out} RPM · intakes at ${o.intake_pct} %${o.short ? ' (not enough even at their limit)' : ''}</span></span></label>`)}`
    : '<p class="muted">Say which way each fan blows to compare the choices.</p>';
}

function renderCooling() {
  $('critical').value = cfg.critical_temp_c;
  renderAirflow();
  $('intakeLimit').value = cfg.intake_limit || 70;
  showDriverWarning();
  renderHeaders();
}

// "gpus": the card of whichever machine is running.
const anyGPU = () => html`<span data-help="The temperature of the graphics card in whichever virtual machine is running (the hottest, if several). Tick this for fans that must cool the card. Other readings of a card, such as its hotspot, are listed apart.">Graphics card (whichever VM has it)</span>`;

// The readings of the machines. With a single machine its own card would say
// the same as the line above, so it is only listed if already ticked.
function vmSensors(ticked) {
  const machines = new Set([...(cfg.vms || []).map(v => v.name), ...Object.keys(status.vms || {})]);
  return Object.values(status.vms || {}).flatMap(vm => (vm.sensors || [])
    .filter(s => machines.size > 1 || s.id !== 'gpu_edge' || ticked('vm:' + vm.vm_name, s.id))
    .map(s => ['vm:' + vm.vm_name, s.id, `${s.label || s.id} (${vm.vm_name})`]));
}

$('critical').addEventListener('change', e => { cfg.critical_temp_c = +e.target.value; markDirty(); });
$('airflowChoices').addEventListener('change', e => {
  if (e.target.name !== 'airflowGoal') return;
  cfg.airflow_goal = e.target.value;
  markDirty();
});
$('intakeLimit').addEventListener('change', e => { cfg.intake_limit = +e.target.value; markDirty(); });

// ---- virtual machines
function renderVMs() {
  const live = status.vms || {};
  const names = [...new Set([...(cfg.vms || []).map(v => v.name), ...Object.keys(live)])];
  $('vmList').innerHTML = names.map(name => {
    const v = (cfg.vms || []).find(x => x.name === name) || { name, enabled: true, os: live[name]?.os };
    return html`<div><span><b>${name}</b> <span class="muted">${v.os || ''} ${live[name] ? '· agent ' + (live[name].version || '') : '· not reporting'}</span></span>
      <span class="row"><label class="row"><input type="checkbox" data-vm="${name}" data-os="${v.os || ''}" ${v.enabled ? 'checked' : ''}/> Use its sensors</label>
      <button class="danger" data-act="removeVM" data-name="${name}">Remove</button></span></div>`;
  }).join('') || '<div class="muted">No machines yet.</div>';
}
$('vmList').addEventListener('change', e => {
  const { vm, os } = e.target.dataset;
  attempt(async () => { await api('/api/v1/vms', { name: vm, os, enabled: e.target.checked }); await load(); });
});
actions.removeVM = b => {
  if (confirm(`Remove ${b.dataset.name}? Its token stops working.`)) {
    attempt(async () => { await api('/api/v1/vms/' + encodeURIComponent(b.dataset.name), undefined, 'DELETE'); await load(); });
  }
};
actions.installer = () => attempt(async () => {
  const name = $('vmName').value.trim(), windows = $('vmOS').value === 'windows';
  if (!/^[A-Za-z0-9._-]+$/.test(name)) throw new Error('Use the VM name: letters, numbers, dots, dashes');
  const net = await api('/api/v1/server');
  let url = location.origin, token = '';
  if (net.tls_enabled) url = `https://${location.hostname}:${net.tls_addr.split(':').pop()}`;
  if (!auth.no_auth) token = (await api(`/api/v1/vms/${encodeURIComponent(name)}/token`, {})).token;
  // The installer that matches this server's version.
  const release = /^v(?!0\.0\.0)\d+\.\d+\.\d+(-[\w.]+)?$/.test(version) ? 'download/' + version : 'latest/download';
  const base = 'https://github.com/dasehe/PFC/releases/' + release;
  const fp = net.tls_enabled ? net.fingerprint : '';
  $('installer').textContent = windows
    ? `irm ${base}/install-agent.ps1 -OutFile $env:TEMP\\pfc-install.ps1; & $env:TEMP\\pfc-install.ps1 -ServerUrl "${url}" -VmName "${name}" ${token ? `-Token "${token}"` : '-NoAuth'}${fp ? ` -Fingerprint "${fp}"` : ''}`
    : `curl -fsSL ${base}/install-agent.sh | sudo bash -s -- --server ${url} --vm ${name}${token ? ` --token ${token}` : ''}${fp ? ` --fingerprint ${fp}` : ''}`;
  $('installer').hidden = false;
  toast(windows ? 'Run it in an administrator PowerShell on the guest' : 'Run it on the guest');
});

// ---- notifications
async function loadAlerts() {
  const a = await api('/api/v1/alerts');
  $('ntfyURL').value = a.settings?.ntfy_url || '';
  $('hookURL').value = a.settings?.webhook_url || '';
  $('alertMsg').textContent = a.last_error ? 'Last delivery failed: ' + a.last_error : '';
  $('events').innerHTML = a.events.map(e => html`<div><span>${e.message}</span><span class="muted">${new Date(e.time).toLocaleString()}</span></div>`).join('') || '<div class="muted">Nothing has happened.</div>';
}
actions.saveAlerts = () => attempt(() => api('/api/v1/alerts/settings', { ntfy_url: $('ntfyURL').value.trim(), webhook_url: $('hookURL').value.trim() }, 'PUT'), 'Saved');
actions.testAlerts = () => attempt(() => api('/api/v1/alerts/test', {}), 'Test sent');

// ---- access
async function loadAccess() {
  const [users, tokens, net, st] = await Promise.all([api('/api/v1/auth/users'), api('/api/v1/auth/tokens'), api('/api/v1/server'), api('/api/v1/auth/status')]);
  auth = { ...auth, ...st };
  $('users').innerHTML = users.map(u => html`<div><b>${u.username}</b><span class="row">
    <select data-user="${u.username}">${option('user', 'Viewer', u.role)}${option('admin', 'Administrator', u.role)}</select>
    <button data-act="resetPassword" data-name="${u.username}">Set password</button><button class="danger" data-act="removeUser" data-name="${u.username}">Remove</button></span></div>`).join('');
  $('tokens').innerHTML = tokens.map(t => html`<div><span>${t.name} <span class="muted">${t.role === 'admin' ? 'administrator' : 'read only'}</span></span><button class="danger" data-act="removeToken" data-name="${t.name}">Revoke</button></div>`).join('') || '<div class="muted">No tokens.</div>';
  $('guestOn').checked = st.guest_enabled;
  $('noAuth').checked = st.no_auth;
  $('perVM').checked = net.shared_agent_token_disabled;
}
const userPath = name => '/api/v1/auth/users/' + encodeURIComponent(name);
actions.addUser = () => attempt(async () => {
  await api('/api/v1/auth/users', { username: $('newUser').value, password: $('newPass').value, role: $('newRole').value });
  $('newUser').value = $('newPass').value = '';
  await loadAccess();
}, 'User added');
$('users').addEventListener('change', e => attempt(async () => {
  try { await api(userPath(e.target.dataset.user), { role: e.target.value }, 'PUT'); } finally { await loadAccess(); }
}, 'Role changed'));
actions.resetPassword = b => {
  const password = prompt(`New password for ${b.dataset.name}:`);
  if (password) attempt(() => api(userPath(b.dataset.name), { password }, 'PUT'), 'Password set');
};
actions.removeUser = b => {
  if (confirm(`Remove ${b.dataset.name}?`)) attempt(async () => { await api(userPath(b.dataset.name), undefined, 'DELETE'); await loadAccess(); });
};
actions.addToken = () => attempt(async () => {
  const t = await api('/api/v1/auth/tokens', { name: $('tokenName').value, role: $('tokenRole').value });
  $('tokenShown').textContent = 'Copy it now, it is not shown again:\n' + t.token;
  $('tokenShown').hidden = false;
  $('tokenName').value = '';
  await loadAccess();
});
actions.removeToken = b => {
  if (confirm(`Revoke ${b.dataset.name}?`)) attempt(async () => { await api('/api/v1/auth/tokens/' + encodeURIComponent(b.dataset.name), undefined, 'DELETE'); await loadAccess(); });
};
$('guestOn').addEventListener('change', e => attempt(() => api('/api/v1/auth/settings', { guest_enabled: e.target.checked }, 'PUT'), 'Saved'));
$('noAuth').addEventListener('change', e => attempt(() => api('/api/v1/auth/settings', { no_auth: e.target.checked }, 'PUT'), 'Saved'));
$('perVM').addEventListener('change', e => attempt(() => api('/api/v1/server', { shared_agent_token_disabled: e.target.checked }, 'PUT'), 'Saved'));
actions.newAgentToken = () => {
  if (confirm('Replace the shared agent token? Agents using it must be installed again.')) {
    attempt(() => api('/api/v1/auth/settings', { regenerate_token: true }, 'PUT'), 'Replaced');
  }
};

// ---- network
async function loadNetwork() {
  const s = await api('/api/v1/server');
  $('tlsOn').checked = s.tls_enabled;
  $('tlsOnly').checked = s.https_only;
  $('frames').value = s.frame_ancestors.join('\n');
  $('cors').value = s.cors_origins.join('\n');
  $('fingerprint').textContent = s.tls_enabled ? 'Certificate SHA-256: ' + s.fingerprint : '';
}
actions.saveNetwork = () => attempt(async () => {
  const res = await api('/api/v1/server', { tls_enabled: $('tlsOn').checked, https_only: $('tlsOnly').checked, frame_ancestors: lines('frames'), cors_origins: lines('cors') }, 'PUT');
  $('netMsg').textContent = res.restarting ? 'Restarting the server…' : 'Saved.';
  setTimeout(() => attempt(loadNetwork), res.restarting ? 5000 : 100);
});

// ---- backup
actions.backup = () => attempt(async () => {
  const res = await request('/api/v1/backup/export?include_auth=' + $('withAuth').checked);
  if (!res.ok) throw new Error('Backup failed');
  const a = document.createElement('a');
  a.href = URL.createObjectURL(await res.blob());
  a.download = `pfc-backup-${new Date().toISOString().slice(0, 10)}.json`;
  a.click();
  URL.revokeObjectURL(a.href);
});
actions.pickRestore = () => $('restoreFile').click();
$('restoreFile').addEventListener('change', e => attempt(async () => {
  const file = e.target.files[0];
  e.target.value = '';
  if (!file) return;
  const text = await file.text();
  const info = await api('/api/v1/backup/inspect', text);
  const warning = info.is_newer_schema || info.is_downgrade ? '\nIt comes from a newer version: some settings will be ignored.' : '';
  if (!confirm(`Restore ${file.name}? The current configuration is saved first.${warning}`)) return;
  await api('/api/v1/backup/restore', text);
  await load();
  $('backupMsg').textContent = 'Restored.';
}));
