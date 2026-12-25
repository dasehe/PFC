// Loaded last: everything else is defined.
connect();
setInterval(tick, 2000);
setInterval(pollAlerts, 5000);
setTimeout(pollAlerts, 1500);
setInterval(() => { if ($('tab-history').classList.contains('active')) loadHistory(); }, 15000);
