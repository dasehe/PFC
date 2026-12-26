// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Loaded last: everything else is defined.
connect();
setInterval(tick, 2000);
setInterval(pollAlerts, 5000);
setTimeout(pollAlerts, 1500);
// Short ranges move fast, so they refresh more often.
let historyAge = 0;
setInterval(() => {
  const every = { '1m': 2, '5m': 2, '10m': 5, '30m': 5 }[$('histRange').value] || 15;
  if (++historyAge < every || document.hidden || !$('tab-history').classList.contains('active')) return;
  historyAge = 0;
  loadHistory();
}, 1000);
