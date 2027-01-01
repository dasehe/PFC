// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// AutoTune, and the one switch that shows or hides everything else.
let advanced = localStorage.getItem('pfc.advanced') === '1';
let tuning = false, tuneTimer = null, tuneResult = null;

function applyAdvanced() {
  document.body.classList.toggle('simple', !advanced);
  $('advancedOn').checked = advanced;
  if (!advanced && $('sub-advanced').classList.contains('active')) showSub('profiles');
}
$('advancedOn').addEventListener('change', e => {
  advanced = e.target.checked;
  localStorage.setItem('pfc.advanced', advanced ? '1' : '');
  applyAdvanced();
  if (!advanced && arranging) { arranging = false; applyLayout(); }
  gpuKeys = '';
  renderOverview();
  updateLive();
});
applyAdvanced();

// The profile AutoTune starts from: the one in use.
const tuneBase = () => (status.preset === 'custom' ? cfg.cooling_profile || '' : status.preset);
const tuneBox = content => { $('tunePanel').hidden = !content; $('tunePanel').innerHTML = content || ''; };

actions.openTune = () => {
  showTab('overview');
  if (dirty || pendingPreset) return toast('Save or discard your changes first', true);
  tuneBox(html`<h2>AutoTune</h2>
    <p class="muted">Finds the slowest speed of each group of fans that still cools: it slows them step by step while each step costs less than 1 °C, and tries not to pass 80 °C. It takes 15 to 30 minutes and the result is a new profile; the ones you have are not touched.</p>
    <label class="row"><input type="checkbox" id="tuneOwnLoad" /> I will run the game or program myself (to tune for the graphics card). Otherwise PFC keeps the processor busy.</label>
    <div class="row wrap"><button class="primary" data-act="startTune">Start</button><button data-act="closeTune">Cancel</button></div>`);
  $('tunePanel').scrollIntoView({ behavior: 'smooth' });
};
actions.closeTune = () => {
  if (tuneResult) localStorage.setItem('pfc.tuneSeen', tuneResult.name);
  tuneResult = null;
  tuneBox('');
};
actions.startTune = () => attempt(async () => {
  const own = $('tuneOwnLoad').checked;
  if (!own && !confirm('Every processor core will be busy until it ends, which slows down your virtual machines meanwhile. Continue?')) return;
  await api('/api/v1/autotune', { base: tuneBase(), cpu_load: !own });
  watchTune();
});
actions.stopTune = () => attempt(() => api('/api/v1/autotune', { stop: true }));

function watchTune() {
  clearInterval(tuneTimer);
  tuning = true;
  tuneTimer = setInterval(() => pollTune().catch(() => {}), 2000);
  pollTune().catch(() => {});
}

async function pollTune() {
  const t = await api('/api/v1/autotune');
  tuning = Boolean(t.active);
  const temps = Object.entries(t.temps || {}).map(([k, v]) => `${k} ${Math.round(v)} °C`).join(' · ');
  if (t.active) {
    return tuneBox(html`<div class="row between wrap"><span><b>AutoTune</b> · ${t.stage} <span class="muted">${temps}</span></span><button data-act="stopTune" class="danger admin">Stop</button></div><div class="bar"><i style="width:${t.progress_pct || 0}%"></i></div>`);
  }
  clearInterval(tuneTimer);
  if (t.error) return tuneBox(html`<p class="warnText">AutoTune: ${t.error}</p><button data-act="closeTune">Close</button>`);
  if (!t.draft) return tuneBox('');
  tuneResult = t.draft;
  tuneBox(html`<h2>AutoTune finished</h2>
    <p class="muted">Under that load: ${temps}. These are the slowest speeds that held it.</p>
    <table class="plain"><tbody>${t.groups.map(g => html`<tr><td><b>${g.name}</b></td><td>${g.pct} %${g.rpm ? ` · about ${g.rpm} RPM` : ''}</td><td class="muted">${g.note || ''}</td></tr>`)}</tbody></table>
    <details><summary>What each speed tried cost</summary><table class="plain"><tbody>${(t.steps || []).map(s => html`<tr><td>${s.group}</td><td>${s.pct} %</td><td>${s.temp_c} °C</td><td class="muted">${s.cost_c > 0 ? `+${s.cost_c}` : s.cost_c} °C · ${s.kept ? 'kept' : 'refused'}</td></tr>`)}</tbody></table></details>
    <div class="row wrap admin"><button class="primary lockable" data-act="useTuned">Save and use this profile</button><button class="lockable" data-act="editTuned">Adjust it first</button><button data-act="closeTune">Discard</button></div>`);
}

actions.useTuned = () => attempt(async () => {
  await api('/api/v1/profiles', { ...tuneResult, apply: true });
  actions.closeTune();
  await load();
}, 'Saved and in use');
actions.editTuned = () => {
  draft = structuredClone(tuneResult);
  openResponse.clear();
  actions.closeTune();
  showSubprofiles();
};

// A run started before this page was opened, or finished and not yet looked
// at, is picked up again.
setTimeout(() => { if (cfg && isAdmin()) api('/api/v1/autotune').then(t => (t.active || (t.draft && t.draft.name !== localStorage.getItem('pfc.tuneSeen'))) && watchTune()).catch(() => {}); }, 2500);
