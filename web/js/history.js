// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// History charts, alert banner and updates.
const COLORS = ['#3b82f6', '#3fb950', '#d29922', '#f85149', '#a371f7', '#39c5cf', '#db6d28', '#e85aad'];

function lineChart(box, samples, field, unit) {
  const names = [...new Set(samples.flatMap(s => Object.keys(s[field] || {})))].sort();
  if (!names.length) return (box.innerHTML = '<p class="muted">No data yet.</p>');
  const series = names.map((n, i) => ({ name: n, color: COLORS[i % COLORS.length], points: samples.filter(s => s[field]?.[n] !== undefined).map(s => [s.t, s[field][n]]) }));
  const t0 = samples[0].t, t1 = Math.max(samples.at(-1).t, t0 + 1), span = t1 - t0;
  const when = t => new Date(t * 1000).toLocaleString([], span > 90000 ? { month: 'short', day: 'numeric' } : { hour: '2-digit', minute: '2-digit', second: span <= 600 ? '2-digit' : undefined });
  const legend = series.map(s => html`<span style="white-space:nowrap"><span style="color:${s.color}">●</span> ${s.name}: <b>${Math.round(s.points.at(-1)[1])}${unit}</b></span>`).join('');
  drawChart(box, series, { x0: t0, x1: t1, height: 200, unit, when, label: t => new Date(t * 1000).toLocaleString(),
    extra: `<div class="row wrap muted">${legend}</div>` });
}

async function loadHistory() {
  if (!auth?.authenticated) return;
  const { samples } = await api('/api/v1/history?range=' + $('histRange').value);
  lineChart($('histTemps'), samples, 'temps', ' °C');
  lineChart($('histRPM'), samples, 'rpm', ' RPM');
  lineChart($('histLoad'), samples, 'load', ' %');
  $('histCardBox').hidden = !samples.some(s => s.card_fan);
  if (!$('histCardBox').hidden) lineChart($('histCards'), samples, 'card_fan', ' %');
}
$('histRange').addEventListener('change', () => attempt(loadHistory));

async function pollAlerts() {
  if (!cfg || !$('login').hidden || document.hidden) return;
  try {
    const a = await api('/api/v1/alerts');
    const seen = new Set();
    const open = a.events.filter(e => !e.resolved && a.active.includes(e.key) && !seen.has(e.key) && seen.add(e.key));
    $('alertBanner').hidden = !open.length;
    $('alertBanner').innerHTML = open.map(e => html`<div>${e.message}</div>`).join('');
  } catch {}
}

let latest = '';
// A newer version is shown in colour, here and as a dot on the About tab.
async function checkUpdate() {
  const r = await api('/api/v1/update/check?channel=' + $('channel').value);
  latest = r.latest?.tag_name || '';
  const other = latest && latest !== version;
  const older = other && latest.localeCompare(version, undefined, { numeric: true }) < 0;
  const newer = Boolean(other && !older);
  $('updateBtn').hidden = !other;
  $('updateBtn').textContent = older ? 'Go back' : 'Update';
  $('updateInfo').textContent = !other ? `${version} is up to date.` : older ? `Installed ${version}; this channel has the older ${latest}.` : `Update available: ${latest} (installed ${version}).`;
  $('updateInfo').classList.toggle('available', newer);
  document.querySelector('#nav [data-tab=about]').classList.toggle('available', newer);
}
actions.checkUpdate = () => attempt(async () => {
  $('updateInfo').textContent = 'Checking…';
  $('updateInfo').classList.remove('available');
  await checkUpdate();
});
$('channel').addEventListener('change', () => checkUpdate().catch(() => {}));
actions.applyUpdate = () => {
  const older = latest.localeCompare(version, undefined, { numeric: true }) < 0;
  if (!confirm(`${older ? 'Go back' : 'Update'} from ${version} to ${latest}? Server and agents are updated and the configuration is backed up first.`)) return;
  attempt(async () => {
    await api('/api/v1/update', { channel: $('channel').value, target: 'all' });
    $('updateInfo').textContent = 'Restarting…';
    setTimeout(() => location.reload(), 8000);
  });
};
