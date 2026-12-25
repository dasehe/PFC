// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

let lastUpdateData = null;

function parseVerJs(v) {
  v = String(v || '').trim().replace(/^v/, '');
  let pre = '';
  const dash = v.indexOf('-');
  if (dash >= 0) { pre = v.slice(dash + 1); v = v.slice(0, dash); }
  const p = v.split('.').map(x => parseInt(x, 10) || 0);
  return { major: p[0] || 0, minor: p[1] || 0, patch: p[2] || 0, pre };
}
function cmpVerJs(a, b) {
  const A = parseVerJs(a), B = parseVerJs(b);
  if (A.major !== B.major) return A.major < B.major ? -1 : 1;
  if (A.minor !== B.minor) return A.minor < B.minor ? -1 : 1;
  if (A.patch !== B.patch) return A.patch < B.patch ? -1 : 1;
  if (A.pre === B.pre) return 0;
  if (A.pre === '') return 1;
  if (B.pre === '') return -1;
  return A.pre < B.pre ? -1 : 1;
}

const pendingAgentTargets = {};

function syncAgentsFromHeartbeat() {
  if (!lastUpdateData || !statusData) return;
  const liveVMs = statusData.vms || {};
  const agents = lastUpdateData.agents || [];
  let changed = false;
  const srv = lastUpdateData.server || {};

  // Update versions of already-listed agents from live heartbeat.
  agents.forEach(a => {
    const vm = liveVMs[a.vm_name];
    if (vm && vm.version && vm.version !== a.current_version) {
      a.current_version = vm.version;
      changed = true;
    }
    if (pendingAgentTargets[a.vm_name] && a.current_version === pendingAgentTargets[a.vm_name]) {
      delete pendingAgentTargets[a.vm_name];
      changed = true;
    }
  });

  // Add newly connected agents that were not in the last check.
  Object.values(liveVMs).forEach(vm => {
    if (!agents.some(a => a.vm_name === vm.vm_name)) {
      agents.push({
        vm_name: vm.vm_name,
        os: vm.os || 'linux',
        arch: vm.arch || 'amd64',
        current_version: vm.version || '?',
        dev: srv.dev,
        stable: srv.stable
      });
      changed = true;
    }
  });

  if (changed) {
    lastUpdateData.agents = agents;
    renderUpdateTable();
    const el = document.getElementById('updateStatus');
    if (el && Object.keys(pendingAgentTargets).length === 0 && /Queued update|Updating/i.test(el.textContent || '')) {
      el.textContent = 'All agent updates completed.';
    }
  }
}

function renderUpdateTable() {
  const box = document.getElementById('updateVariants');
  if (!lastUpdateData) return;
  const ch = document.getElementById('updateChannel').value;
  const srv = lastUpdateData.server || {};
  const rows = [
    {
      name: `<strong>Server</strong> <small style="color:var(--muted)">(${currentServerLabel()})</small>`,
      cur: srv.current_version || '?',
      dev: srv.dev?.tag_name || '—',
      stable: srv.stable?.tag_name || '—',
      pending: ''
    },
    ...(lastUpdateData.agents || []).map(a => ({
      name: `<strong>Agent: ${a.vm_name}</strong> <small style="color:var(--muted)">(${a.os}/${a.arch})</small>`,
      cur: a.current_version || '?',
      dev: a.dev?.tag_name || '—',
      stable: a.stable?.tag_name || '—',
      pending: pendingAgentTargets[a.vm_name] || ''
    }))
  ];
  const thStyle = 'text-align:left;padding:6px 8px;border-bottom:1px solid var(--border);color:var(--muted);font-size:0.74rem';
  const tdStyle = 'padding:7px 8px;border-bottom:1px solid var(--border);font-size:0.8rem';
  const availLabel = ch === 'dev' ? 'Available (Dev)' : 'Available (Stable)';
  const availColor = ch === 'dev' ? 'var(--amber)' : '#3fb950';
  const bodyHtml = rows.map(r => {
    const target = ch === 'dev' ? r.dev : r.stable;
    const cmp = (target && target !== '—') ? cmpVerJs(target, r.cur) : 0;
    const isDown = cmp < 0;
    const isUpd = cmp > 0;
    let statusPill = '';
    if (r.pending) {
      statusPill = `<span class="pill warn" style="font-size:0.7rem">Updating → ${r.pending}</span>`;
    } else if (isDown) {
      statusPill = `<span class="pill warn" style="font-size:0.7rem">Downgrade</span>`;
    } else if (isUpd) {
      statusPill = `<span class="pill warn" style="font-size:0.7rem">Update available</span>`;
    } else if (target === '—') {
      statusPill = `<span class="pill" style="font-size:0.7rem">—</span>`;
    } else {
      statusPill = `<span class="pill ok" style="font-size:0.7rem">Up to date</span>`;
    }
    const tStyle = isDown ? 'color:var(--amber);font-weight:700' : (isUpd ? `color:${availColor};font-weight:700` : '');
    return `<tr>
      <td style="${tdStyle}">${r.name}</td>
      <td style="${tdStyle}"><span class="pill" style="font-size:0.72rem;color:var(--text)">${r.cur}</span></td>
      <td style="${tdStyle};${tStyle}">${target}</td>
      <td style="${tdStyle}">${statusPill}</td>
    </tr>`;
  }).join('');
  const noAgentsNote = !(lastUpdateData.agents || []).length
    ? `<div class="hint" style="margin-top:6px">No VM agents connected.</div>`
    : '';
  box.innerHTML = `<div style="overflow-x:auto"><table style="width:100%;border-collapse:collapse">
    <thead><tr>
      <th style="${thStyle}">Component</th>
      <th style="${thStyle}">Installed</th>
      <th style="${thStyle}">${availLabel}</th>
      <th style="${thStyle}">Status</th>
    </tr></thead>
    <tbody>${bodyHtml}</tbody>
  </table></div>${noAgentsNote}`;
}

async function checkUpdate() {
  const el = document.getElementById('updateStatus');
  el.textContent = 'Checking GitHub (Dev & Stable for Server + Agents)...';
  try {
    lastUpdateData = await api('/api/v1/update/check');
    el.textContent = '';
    renderUpdateTable();
  } catch (e) { el.textContent = 'Check failed: ' + e.message; }
}

function closeUpdateModal() {
  document.getElementById('updateConfirmModal').style.display = 'none';
}

async function applyUpdate() {
  const ch = document.getElementById('updateChannel').value;
  const target = document.getElementById('updateTarget').value;
  const srv = lastUpdateData?.server || {};
  const curVer = srv.current_version || '?';
  const nextVer = (ch === 'dev' ? srv.dev?.tag_name : srv.stable?.tag_name) || '?';
  const isDown = nextVer !== '?' && cmpVerJs(nextVer, curVer) < 0;
  const curP = parseVerJs(curVer), nxtP = parseVerJs(nextVer);
  const majorMinorChange = nextVer !== '?' && (curP.major !== nxtP.major || curP.minor !== nxtP.minor);

  document.getElementById('updModalTitle').textContent = isDown ? 'Confirm Downgrade' : 'Confirm Update';
  let msg = `Target: <strong>${target}</strong> · Channel: <strong>${ch}</strong><br/>Server: <strong>${curVer}</strong> → <strong>${nextVer}</strong>`;
  msg += `<br/><br/>The server automatically saves an internal backup of <code>config.json</code> and its previous binary (<code>.bak</code>).`;
  if (isDown) {
    msg += `<br/><br/><span style="color:var(--amber)"><strong>Warning (Downgrade):</strong> Moving to an older version may not include newer UI features.</span>`;
    if (majorMinorChange) {
      msg += `<br/><span style="color:var(--red)">Major/minor version change detected — downloading a Full Backup first is strongly recommended.</span>`;
    }
  }
  document.getElementById('updModalBody').innerHTML = msg;
  document.getElementById('updateConfirmModal').style.display = 'flex';
}

async function confirmUpdate(downloadFirst) {
  closeUpdateModal();
  if (downloadFirst) await downloadFullBackup();
  const ch = document.getElementById('updateChannel').value;
  const target = document.getElementById('updateTarget').value;
  const el = document.getElementById('updateStatus');
  el.textContent = 'Saving backup & applying update...';
  try {
    const res = await api('/api/v1/update', { method: 'POST', body: JSON.stringify({ channel: ch, target }) });
    const agentTargets = res.agent_targets || {};
    Object.entries(agentTargets).forEach(([vm, tag]) => { pendingAgentTargets[vm] = tag; });
    const agentCount = Object.keys(agentTargets).length;
    renderUpdateTable();
    if (res.restarting) {
      el.textContent = `Server -> ${res.updated_to} (restarting, page will reload)...${agentCount ? ` · ${agentCount} agent(s) queued` : ''}`;
      const waitOnline = setInterval(async () => {
        try {
          const h = await fetch('/api/v1/health?_=' + Date.now(), { cache: 'no-store' });
          if (h.ok) {
            clearInterval(waitOnline);
            window.location.replace(window.location.pathname + '?v=' + Date.now());
          }
        } catch {}
      }, 700);
    } else {
      el.textContent = `Queued update for ${agentCount} connected agent(s).`;
    }
  } catch (e) { el.textContent = 'Update failed: ' + e.message; }
}

let asPollTimer = null;

async function checkHardwareDoctor() {
  const box = document.getElementById('asDiagBox');
  box.textContent = 'Checking motherboard, kernel drivers, sensors, and PWM channels...';
  try {
    const rep = await api('/api/v1/autosetup/diagnose');
    const info = `<div style="margin-bottom:6px"><strong>${rep.board_vendor || 'Unknown'} ${rep.board_name || ''}</strong> · kernel <code>${rep.kernel || '?'}</code> · ${rep.temp_count} temps · <strong>${rep.pwm_count} PWM</strong></div>
      <div style="margin-bottom:8px;color:${rep.pwm_count > 0 ? '#3fb950' : 'var(--amber)'}">${rep.summary}</div>`;
    const acts = (rep.actions || []).map(a => `
      <div class="sensor-row" style="gap:8px">
        <span><strong>${a.title}</strong> ${a.recommended ? '<span class="pill warn" style="font-size:0.65rem">Recommended</span>' : ''}<br/><small style="color:var(--muted)">${a.description}</small></span>
        <button onclick="installDriverAction('${a.id}')" style="font-size:0.74rem;padding:4px 8px;flex-shrink:0">Install</button>
      </div>
    `).join('');
    box.innerHTML = info + (acts || '');
  } catch (e) {
    box.innerHTML = `<span style="color:var(--red)">Check failed: ${e.message}</span>`;
  }
}

async function installDriverAction(actionId) {
  if (!confirm(`Run driver action "${actionId}" on this server? This may install packages via apt and load a kernel module.`)) return;
  const box = document.getElementById('asProgressBox');
  const log = document.getElementById('asLog');
  box.style.display = 'block';
  document.getElementById('asStepText').textContent = `Running ${actionId}...`;
  document.getElementById('asPctText').textContent = '...';
  document.getElementById('asBar').style.width = '50%';
  log.textContent = 'Installing (this can take 1-2 minutes for DKMS)...';
  try {
    const res = await api('/api/v1/autosetup/install-driver', { method: 'POST', body: JSON.stringify({ action_id: actionId }) });
    document.getElementById('asStepText').textContent = res.ok ? `Completed ${actionId}` : `Failed ${actionId}`;
    document.getElementById('asPctText').textContent = '100%';
    document.getElementById('asBar').style.width = '100%';
    log.textContent = res.output || res.error || 'Done.';
    await checkHardwareDoctor();
    await connect();
  } catch (e) {
    document.getElementById('asStepText').textContent = `Error running ${actionId}`;
    log.textContent = e.message;
  }
}

async function runFullAutoSetup() {
  const install_drivers = document.getElementById('asInstallDrivers').checked;
  const calibrate = document.getElementById('asCalibrate').checked;
  if (!confirm('Run Full Auto-Setup? This will scan PWM channels, optionally install missing drivers, calibrate fans (Spin-Off/Spin-On), and generate default curves & profiles.')) return;
  try {
    await api('/api/v1/autosetup/start', { method: 'POST', body: JSON.stringify({ install_drivers, calibrate }) });
    document.getElementById('asProgressBox').style.display = 'block';
    if (asPollTimer) clearInterval(asPollTimer);
    asPollTimer = setInterval(pollAutoSetup, 2000);
    pollAutoSetup();
  } catch (e) {
    alert('Auto-Setup failed to start: ' + e.message);
  }
}

async function pollAutoSetup() {
  try {
    const st = await api('/api/v1/autosetup/status');
    document.getElementById('asStepText').textContent = `${st.step || 'running'}: ${st.message || ''}`;
    document.getElementById('asPctText').textContent = `${st.progress_pct || 0}%`;
    document.getElementById('asBar').style.width = `${st.progress_pct || 0}%`;
    document.getElementById('asLog').textContent = (st.log || []).join('\n');
    if (!st.active && st.done) {
      clearInterval(asPollTimer);
      asPollTimer = null;
      await connect();
      await checkHardwareDoctor();
    }
  } catch {}
}
