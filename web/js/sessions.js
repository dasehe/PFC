// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Sessions: record a real load, read what it says and compare two.
let sessionList = [], shownSession = '', shownReport = null, shownGame = '';

const clock = s => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, '0')}`;
// What the user wants; each goal holds its own temperature under load.
const goalTemp = { quiet: 80, balanced: 72, performance: 65 };
let goal = localStorage.getItem('pfc.goal');
if (!goalTemp[goal]) goal = 'balanced';
const targets = () => `cpu=${goalTemp[goal]}&gpu=${goalTemp[goal]}`;

const spotWarnings = r => (r.spots || []).filter(s => s.warning).map(s => html`<p class="warnText">⚠ ${s.warning}</p>`);

function proposalBox(list, button) {
  const p = (list || []).find(x => x.goal === goal);
  if (!p) return html`<p class="muted">Record at least a few minutes to get a proposal.</p>`;
  return html`<p><b>Proposal: fans around ${p.power_pct} %${p.predicted_c ? `, about ${p.predicted_c} °C` : ''}</b> <span class="muted">(goal ${p.target_c} °C)</span></p>
    <p class="muted">${p.points.map(x => `${x.temp_c}° → ${x.pwm} %`).join(', ')}. ${p.note}</p>
    <div class="row admin"><button class="primary lockable" data-act="${button}">Use it for this game</button></div>`;
}

async function loadSessions() {
  if (!auth?.authenticated) return;
  sessionList = (await api('/api/v1/sessions')).sessions;
  const active = sessionList.find(s => s.active);
  $('recordBtn').hidden = Boolean(active);
  $('stopRecordBtn').hidden = !active;
  $('sessionName').disabled = Boolean(active);
  $('recording').textContent = active ? `● Recording "${active.name}" ${clock(active.end - active.start)}${active.learn ? ' · trying fan speeds' : ''}` : '';
  $('learnOn').disabled = Boolean(active);
  document.querySelectorAll('#goalSwitch button').forEach(b => b.classList.toggle('active', b.dataset.goal === goal));
  $('sessionList').innerHTML = sessionList.filter(s => !s.active).map(s => html`<div>
    <span><b>${s.name}</b> <span class="muted">${new Date(s.start * 1000).toLocaleString()} · ${clock(s.end - s.start)} · ${title(s.behaviour) || 'BIOS'}${s.machines ? ' · ' + s.machines.join(', ') : ''}</span></span>
    <span class="row"><button data-act="viewSession" data-id="${s.id}">View</button><button class="danger admin" data-act="deleteSession" data-id="${s.id}" data-name="${s.name}">Delete</button></span></div>`).join('')
    || '<div class="muted">No recordings yet.</div>';
  const games = (await api('/api/v1/games')).games;
  $('gamesCard').hidden = !games.length;
  $('gameList').innerHTML = games.map(g => html`<div><span><b>${g.name}</b> <span class="muted">${g.sessions} recording${g.sessions > 1 ? 's' : ''} · ${clock(g.seconds)}</span></span>
    <button data-act="gameBest" data-name="${g.name}">Best option</button></div>`).join('');
  if (shownGame && !games.some(g => g.name === shownGame)) { shownGame = ''; $('gameReport').innerHTML = ''; }
}

// ---- one game, judged on all its recordings
let gameReport = null;
actions.gameBest = b => attempt(() => showGame(b.dataset.name));

async function showGame(name) {
  const g = await api(`/api/v1/games/report?name=${encodeURIComponent(name)}&${targets()}`);
  shownGame = name;
  gameReport = g;
  const r = g.report;
  $('gameReport').innerHTML = html`<h3>${g.name}</h3>${r.advice.map(a => html`<p><b>${a}</b></p>`)}
    <table><thead><tr><td>Behaviour</td><td>Recorded</td><td>Peak</td><td>Over target</td><td>Fans</td></tr></thead><tbody>${r.trials.map(t => html`<tr><td>${title(t.behaviour) || 'BIOS'}${t.behaviour === r.behaviour ? ' ✓' : ''}</td><td>${t.sessions} × · ${clock(t.seconds)}</td><td>${t.peak_c} °C</td><td>${t.above_pct} %</td><td>${t.fan_pct} %</td></tr>`)}</tbody></table>
    ${spotWarnings(r)}${proposalBox(r.proposals, 'useGame')}`;
}

actions.record = () => attempt(async () => {
  await api('/api/v1/sessions', { name: $('sessionName').value, learn: $('learnOn').checked });
  await loadSessions();
  await checkRecording();
});
actions.stopRecord = () => attempt(async () => {
  const done = await api('/api/v1/sessions/stop', {});
  await checkRecording();
  await loadSessions();
  await showSession(done.id);
});
actions.viewSession = b => attempt(() => showSession(b.dataset.id));
actions.deleteSession = b => {
  if (!confirm(`Delete the recording "${b.dataset.name}"?`)) return;
  attempt(async () => {
    await request(`/api/v1/sessions/${b.dataset.id}`, { method: 'DELETE' }).then(r => { if (!r.ok) throw new Error('Could not delete'); });
    if (shownSession === b.dataset.id) { shownSession = ''; $('sessionReport').hidden = true; }
    await loadSessions();
  });
};

async function showSession(id) {
  const main = await api(`/api/v1/sessions/${id}?${targets()}`);
  const otherId = shownSession === id ? $('compareWith').value : '';
  shownSession = id;
  shownReport = main;
  const s = main.session, r = main.report;
  $('sessionReport').hidden = false;
  $('reportTitle').textContent = `${s.name} · ${clock(r.seconds)}`;
  $('compareWith').innerHTML = [html`<option value="">nothing</option>`, ...sessionList.filter(x => x.id !== id && !x.active).map(x => option(x.id, `${x.name} · ${new Date(x.start * 1000).toLocaleString()}`, otherId))].join('');
  const other = otherId ? await api(`/api/v1/sessions/${otherId}?${targets()}`) : null;
  $('proposal').innerHTML = proposalBox(r.proposals, 'useSession');
  $('advice').innerHTML = html`${spotWarnings(r)}${r.advice.map(a => html`<p>${a}</p>`)}`;
  const tried = $('replayCurve').value;
  $('replayCurve').innerHTML = [html`<option value="">no other curve</option>`, ...cfg.curves.map(c => option(c.id, c.name, tried))].join('');
  const curveTried = cfg.curves.find(c => c.id === $('replayCurve').value);
  const replay = curveTried ? await api(`/api/v1/sessions/${id}/replay`, { curve: curveTried }) : null;
  $('replayNote').textContent = replay ? `Dashed: "${curveTried.name}" would have averaged ${replay.average_pct} % over this recording.` : '';
  drawSessions(main, other, replay && { name: `${curveTried.name} (what if)`, points: replay.points });
  const row = (name, a, b) => html`<tr><td>${name}</td><td>${a}</td>${other ? html`<td class="muted">${b}</td>` : ''}</tr>`;
  const find = (list, name) => list.find(x => x.name === name);
  const temp = x => (x ? `${x.max} °C max · ${x.avg} avg · ${x.above_pct} % over ${x.target}°` : '—');
  const fan = x => (x ? `${x.avg_pct} % avg · ${x.max_pct} % max · ${x.avg_rpm} RPM · ${x.swings} swings/10 min` : '—');
  const use = (x, unit) => (x ? `${x.avg} ${unit} avg · ${x.max} ${unit} max` : '—');
  const spot = x => (x ? `${x.max} °C max · ${x.gap}° over the GPU usually, ${x.max_gap}° at most` : '—');
  $('sessionStats').innerHTML = html`<table><thead>${row('', s.name, other?.session.name)}</thead><tbody>
    ${r.temps.map(t => row(t.name, temp(t), temp(other && find(other.report.temps, t.name))))}
    ${(r.loads || []).map(x => row(`${x.name} load`, use(x, '%'), use(other && find(other.report.loads || [], x.name), '%')))}
    ${(r.powers || []).map(x => row(`${x.name} power`, use(x, 'W'), use(other && find(other.report.powers || [], x.name), 'W')))}
    ${(r.spots || []).map(x => row(`${x.name} hotspot`, spot(x), spot(other && find(other.report.spots || [], x.name))))}
    ${r.fans.map(f => row(f.name, fan(f), fan(other && find(other.report.fans, f.name))))}</tbody></table>`;
}

function drawSessions(main, other, replay) {
  const series = (data, label, color, value) => ({
    name: label, color,
    points: data.session.samples.map(x => [x.t - data.session.start, value(x)]).filter(p => p[1] !== undefined),
  });
  const hottest = x => x.temps?.Hottest;
  const power = x => { const v = Object.values(x.fans || {}).map(f => f.pct); return v.length ? v.reduce((a, b) => a + b, 0) / v.length : undefined; };
  const sets = other ? [[main, main.session.name], [other, other.session.name + ' (compared)']] : [[main, main.session.name]];
  const end = Math.max(1, ...sets.map(([d]) => d.session.end - d.session.start));
  for (const [box, value, unit] of [['sessionTemps', hottest, ' °C'], ['sessionFans', power, ' %']]) {
    const lines = sets.map(([d, label], i) => series(d, label, i ? 'var(--muted)' : box === 'sessionTemps' ? 'var(--hot)' : 'var(--accent)', value));
    if (replay && box === 'sessionFans') lines.push({ name: replay.name, color: 'var(--ok)', points: replay.points, dashed: true });
    if (lines.every(l => !l.points.length)) { $(box).innerHTML = '<p class="muted">No readings.</p>'; continue; }
    drawChart($(box), lines, { x0: 0, x1: end, height: 170, unit, max: unit === ' %' ? 100 : 0, when: clock, label: t => `At ${clock(t)}` });
  }
}

// The curve a new one is modelled on: one that reads processor and cards, not
// a pump's or a single card's.
function systemCurve(fans) {
  return cfg.curves.find(c => c.id === `${status.preset}-system`)
    || fans.map(f => cfg.curves.find(c => c.id === f.curve_id)).find(c => c?.sources.some(s => s.source === 'gpus'))
    || cfg.curves.find(c => c.sources.some(s => s.source === 'gpus')) || cfg.curves[0];
}

// One click: a Custom curve named after the game, followed by every fan but
// the pumps, saved and in use.
function useProposal(name, list) {
  const p = list.find(x => x.goal === goal);
  if (dirty) return toast('Save or discard your changes first', true);
  const fans = cfg.fans.filter(f => f.kind !== 'pump' && f.mode !== 'manual' && !['nouveau', 'amdgpu'].includes(f.driver));
  if (!fans.length) return toast('There is no fan this curve could drive', true);
  const base = systemCurve(fans);
  if (!p || !base) return toast('Run the All-in-one setup first', true);
  if (!confirm(`Use a curve called "${name}" on ${fans.map(f => f.name).join(', ')}? The behaviour changes to Custom.`)) return;
  const next = structuredClone(cfg);
  let mine = next.curves.find(c => !c.profile && c.name === name);
  if (mine) mine.points = p.points;
  else next.curves.push(mine = { ...structuredClone(base), id: 'curve-' + Date.now().toString(36), name, profile: undefined, points: p.points });
  mine.combine_mode = 'max';
  next.fans.filter(f => fans.some(x => x.id === f.id)).forEach(f => { f.curve_id = mine.id; });
  attempt(async () => { await api('/api/v1/config', next, 'PUT'); await load(); }, `"${name}" is now in use`);
}
actions.useSession = () => useProposal(shownReport.session.name, shownReport.report.proposals);
actions.useGame = () => useProposal(gameReport.name, gameReport.report.proposals);
$('goalSwitch').addEventListener('click', e => {
  if (!e.target.dataset.goal) return;
  goal = e.target.dataset.goal;
  localStorage.setItem('pfc.goal', goal);
  attempt(async () => {
    await loadSessions();
    if (shownSession) await showSession(shownSession);
    if (shownGame) await showGame(shownGame);
  });
});

for (const el of ['compareWith', 'replayCurve']) {
  $(el).addEventListener('change', () => attempt(async () => {
    if (shownSession) await showSession(shownSession);
  }));
}
setInterval(() => { if ($('tab-sessions').classList.contains('active') && !document.hidden) loadSessions().catch(() => {}); }, 3000);
