// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

// Loaded last: everything else is defined.
connect();
setInterval(tick, 2000);
setInterval(pollAlerts, 5000);
setTimeout(pollAlerts, 1500);
setInterval(() => { if ($('tab-history').classList.contains('active')) loadHistory(); }, 15000);
