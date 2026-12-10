// Apply the saved theme before first paint to avoid a flash.
// A separate file (not inline) so the backend's Content-Security-Policy allows it.
try { var t = localStorage.getItem('labhub.theme.parrot'); if (t === 'dark' || t === 'light') document.documentElement.className = 'th-' + t; } catch (e) {}
