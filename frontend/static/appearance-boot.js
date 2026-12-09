// Applies the last font and theme this browser showed before the page's styles paint, so a
// light theme does not flash dark while the app loads. appearance.ts keeps these keys current.
// A separate file because the content security policy forbids inline scripts.
try {
	var root = document.documentElement;
	var font = localStorage.getItem('retroxide.font');
	var theme = localStorage.getItem('retroxide.theme');
	if (font === 'ubuntu' || font === 'system') root.dataset.font = font;
	// An unknown name matches no stylesheet rule, and appearance.ts corrects it once it loads.
	if (theme && theme !== 'classic' && /^[a-z0-9-]{1,16}$/.test(theme)) root.dataset.theme = theme;
} catch (error) {
	// Storage can be unavailable; the app applies the server's settings once it loads.
}
