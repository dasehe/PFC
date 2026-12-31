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


// What comes out of the recordings: three questions, answered as suggested, and
// next to them how each way of cooling would have gone.
const questions = [
  ['noise', 'Noise', [['quiet', 'As quiet as it can be'], ['normal', 'Some noise is fine'], ['any', 'I do not mind the noise']]],
  ['cooling', 'Temperature under load', [['cool', 'Keep it cool (about 70 °C)'], ['normal', 'Normal (about 76 °C)'], ['warm', 'Warm is fine (about 82 °C)']]],
  ['reaction', 'When the temperature jumps', [['calm', 'Stay calm, ignore short peaks'], ['normal', 'Follow it smoothly'], ['instant', 'Speed up at once']]],
];
const optionNames = { yours: 'Your answers', quiet: 'Quieter', balanced: 'Balanced', performance: 'Coolest' };
const optionMeans = { yours: 'As answered above', quiet: 'Quiet, warm is fine, calm', balanced: 'Some noise, normal, smooth', performance: 'Noise allowed, cool, instant' };
// Each place that shows a result keeps its own answers, on the element (box.tune).

// Recordings of the same name start together; any other can be added.
function startTune(box, name, first) {
  const same = sessionList.filter(s => !s.active && s.name === name).map(s => s.id);
  box.tune = { ids: new Set(first ? [first, ...same] : same), shown: first, answers: null, option: 'yours' };
  attempt(() => showPreview(box));
}

async function showPreview(box) {
  const tune = box.tune, query = [...tune.ids].map(id => `session=${id}`).join('&');
  let preview;
  try {
    preview = await api(`/api/v1/profiles/preview?${query}${tune.answers ? `&${new URLSearchParams(tune.answers)}` : ''}`);
  } catch (e) {
    if (!box.querySelector('.taste')) return void (box.innerHTML = html`<p class="muted">${e.message}</p>`);
    // Too little left to judge: stay with what was there.
    tune.ids = new Set(tune.judged);
    toast(e.message, true);
    return showPreview(box);
  }
  tune.judged = [...tune.ids];
  tune.plan = preview.options.find(o => o.key === tune.option).plan;
  const s = preview.suggestion, recordings = sessionList.filter(x => !x.active);
  box.innerHTML = html`<form class="taste"><h3>How do you want it cooled?</h3>
    ${s.reasons.map(r => html`<p class="muted">${r}</p>`)}
    <div class="row wrap questions">${questions.map(([key, title, answers]) => html`<fieldset><legend>${title}</legend>${answers.map(([v, text]) => html`<label class="row"><input type="radio" name="${key}" value="${v}" ${preview.answers[key] === v ? 'checked' : ''} /> ${text}</label>`)}</fieldset>`)}</div>
    <details class="used" ${tune.open ? 'open' : ''}><summary>Based on ${tune.ids.size} recording${tune.ids.size > 1 ? 's' : ''}, ${s.minutes} minutes</summary>
      <p class="muted">Add other recordings for a finer result.</p>
      ${recordings.map(x => html`<label class="row"><input type="checkbox" name="recording" value="${x.id}" ${tune.ids.has(x.id) ? 'checked' : ''} /> ${x.name} <span class="muted">${new Date(x.start * 1000).toLocaleString()} · ${clock(x.end - x.start)}</span></label>`)}</details></form>
    <div class="options">${preview.options.map(o => html`<button type="button" class="option ${o.key === tune.option ? 'chosen' : ''}" data-act="pickOption" data-key="${o.key}">
      <b>${optionNames[o.key]}${o.recommended ? ' ★' : ''}</b>
      <span>${optionMeans[o.key]}</span>
      <span>Fans ${o.avg_pct} % on average, ${o.peak_pct} % at most</span>
      ${o.predicted_c ? html`<span>About ${o.predicted_c} °C</span>` : ''}
      ${optionCurve(o)}</button>`)}</div>
    <p class="muted">${s.learned ? 'Temperatures are estimated from the speeds PFC tried.' : 'No temperature estimate: for one, record with “Also try fan speeds” ticked.'}</p>
    ${planTable(tune.plan, optionNames[tune.option].toLowerCase())}`;
}

// The curve of the fans that cool the processor, or the first there is.
function optionCurve(o) {
  const g = o.plan.groups.find(x => x.curve);
  return g ? sparkline(g.curve.points) : '';
}

const planTable = (plan, how) => html`<h3>Subprofile "${plan.name}" (${how})</h3>
  <table class="plain"><tbody>${plan.plan.map(f => html`<tr><td><b>${f.name}</b></td><td>${f.does}</td></tr>`)}</tbody></table>
  <div class="row wrap admin"><button class="primary lockable" data-act="usePlan">Save and use this subprofile</button><button class="lockable" data-act="editPlan">Adjust it by hand first</button></div>`;

actions.pickOption = b => {
  const box = b.closest('.planBox');
  box.tune.option = b.dataset.key;
  attempt(() => showPreview(box));
};
for (const id of ['proposal', 'gameReport']) {
  $(id).addEventListener('change', e => {
    const form = e.target.closest('.taste');
    if (!form) return;
    const box = form.parentElement, tune = box.tune;
    const data = new FormData(form), ids = data.getAll('recording');
    if (!ids.length) { e.target.checked = true; return toast('At least one recording', true); }
    if (e.target.name === 'recording') tune.ids = new Set(ids);
    else {
      tune.answers = Object.fromEntries(questions.map(([key]) => [key, data.get(key)]));
      tune.option = 'yours';
    }
    tune.open = form.querySelector('.used').open;
    attempt(() => showPreview(box));
  });
}
// The suggestion can be looked over and changed before saving it.
actions.editPlan = b => {
  const { plan } = b.closest('.planBox').tune;
  draft = { name: plan.name, groups: structuredClone(plan.groups) };
  openResponse.clear();
  showSubprofiles();
};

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
  paint($('sessionList'), sessionList.filter(s => !s.active).map(s => html`<div>
    <span><b>${s.name}</b> <span class="muted">${new Date(s.start * 1000).toLocaleString()} · ${clock(s.end - s.start)} · ${title(s.behaviour) || 'BIOS'}${s.machines ? ' · ' + s.machines.join(', ') : ''}</span></span>
    <span class="row"><button data-act="viewSession" data-id="${s.id}">View</button><button class="danger admin" data-act="deleteSession" data-id="${s.id}" data-name="${s.name}">Delete</button></span></div>`).join('')
    || '<div class="muted">No recordings yet.</div>');
  const games = (await api('/api/v1/games')).games;
  $('gamesCard').hidden = !games.length;
  paint($('gameList'), games.map(g => html`<div><span><b>${g.name}</b> <span class="muted">${g.sessions} recording${g.sessions > 1 ? 's' : ''} · ${clock(g.seconds)}</span></span>
    <button data-act="gameBest" data-name="${g.name}">Best option</button></div>`).join(''));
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
    ${spotWarnings(r)}<div class="planBox"></div>`;
  startTune($('gameReport').querySelector('.planBox'), g.name);
}

actions.record = () => attempt(async () => {
  await api('/api/v1/sessions', { name: $('sessionName').value, learn: $('learnOn').checked });
  await loadSessions();
  await checkRecording();
});
// The end of a recording shows what came out of it.
actions.stopRecord = () => attempt(async () => {
  const done = await api('/api/v1/sessions/stop', {});
  await checkRecording();
  showTab('sessions');
  await loadSessions();
  await showSession(done.id);
  $('sessionReport').scrollIntoView({ behavior: 'smooth' });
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
  // Judged again only for another recording, so the answers given stay.
  if ($('proposal').querySelector('.planBox')?.tune?.shown !== id) {
    $('proposal').innerHTML = '<div class="planBox"></div>';
    startTune($('proposal').querySelector('.planBox'), s.name, id);
  }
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

actions.usePlan = b => attempt(async () => {
  const { plan } = b.closest('.planBox').tune;
  if (dirty) return toast('Save or discard your changes first', true);
  await api('/api/v1/profiles', { name: plan.name, groups: plan.groups, apply: true });
  await load();
}, 'Subprofile saved and in use');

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
