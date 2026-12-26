// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// History charts, alert banner and updates.
const COLORS = ['#3b82f6', '#3fb950', '#d29922', '#f85149', '#a371f7', '#39c5cf', '#db6d28', '#e85aad'];

function lineChart(samples, field) {
  const names = [...new Set(samples.flatMap(s => Object.keys(s[field] || {})))].sort();
  if (!names.length) return '<p class="muted">No data yet.</p>';
  const t0 = samples[0].t, span = Math.max(samples.at(-1).t - t0, 1);
  const top = Math.max(1, ...samples.flatMap(s => Object.values(s[field] || {}))) * 1.1;
  const x = t => 40 + (t - t0) / span * 755, y = v => 170 - v / top * 160;
  let svg = '';
  for (const f of [0, .5, 1]) svg += html`<line x1="40" x2="795" y1="${y(top * f)}" y2="${y(top * f)}" stroke="var(--line)"/><text x="2" y="${y(top * f) + 4}" fill="var(--muted)" font-size="11">${Math.round(top * f)}</text>`;
  names.forEach((n, i) => {
    const pts = samples.filter(s => s[field]?.[n] !== undefined).map(s => `${x(s.t).toFixed(1)},${y(s[field][n]).toFixed(1)}`).join(' ');
    svg += html`<polyline fill="none" stroke="${COLORS[i % COLORS.length]}" stroke-width="1.5" points="${pts}"><title>${n}</title></polyline>`;
  });
  const when = t => new Date(t * 1000).toLocaleString([], span > 90000 ? { month: 'short', day: 'numeric' } : { hour: '2-digit', minute: '2-digit', second: span <= 600 ? '2-digit' : undefined });
  svg += html`<text x="40" y="186" fill="var(--muted)" font-size="11">${when(t0)}</text><text x="795" y="186" fill="var(--muted)" font-size="11" text-anchor="end">${when(t0 + span)}</text>`;
  const last = n => [...samples].reverse().find(s => s[field]?.[n] !== undefined)[field][n];
  const legend = names.map((n, i) => html`<span style="white-space:nowrap"><span style="color:${COLORS[i % COLORS.length]}">●</span> ${n}: ${Math.round(last(n))}</span>`).join('');
  return `<svg class="chart" viewBox="0 0 800 190">${svg}</svg><div class="row wrap muted">${legend}</div>`;
}

async function loadHistory() {
  if (!auth?.authenticated) return;
  const { samples } = await api('/api/v1/history?range=' + $('histRange').value);
  $('histTemps').innerHTML = lineChart(samples, 'temps');
  $('histRPM').innerHTML = lineChart(samples, 'rpm');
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
actions.checkUpdate = () => attempt(async () => {
  $('updateInfo').textContent = 'Checking…';
  const channel = $('channel').value;
  const r = await api('/api/v1/update/check?channel=' + channel);
  latest = r.latest?.tag_name || '';
  const other = latest && latest !== version;
  const older = other && latest.localeCompare(version, undefined, { numeric: true }) < 0;
  $('updateBtn').hidden = !other;
  $('updateBtn').textContent = older ? 'Go back' : 'Update';
  $('updateInfo').textContent = !other ? `${version} is up to date.` : older ? `Installed ${version}; this channel has the older ${latest}.` : `Installed ${version}, available ${latest}.`;
});
actions.applyUpdate = () => {
  const older = latest.localeCompare(version, undefined, { numeric: true }) < 0;
  if (!confirm(`${older ? 'Go back' : 'Update'} from ${version} to ${latest}? Server and agents are updated and the configuration is backed up first.`)) return;
  attempt(async () => {
    await api('/api/v1/update', { channel: $('channel').value, target: 'all' });
    $('updateInfo').textContent = 'Restarting…';
    setTimeout(() => location.reload(), 8000);
  });
};
