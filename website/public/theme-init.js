// Runs before first paint (loaded synchronously from <head>): applies the stored brightness
// (Starlight's key) and colour theme. External file so no inline script is needed.
try {
  var d = document.documentElement
  var m = localStorage.getItem('starlight-theme')
  if (m !== 'light' && m !== 'dark') m = window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
  d.dataset.theme = m
  var t = localStorage.getItem('fjolka-site.theme')
  d.dataset.siteTheme = t === 'glut' || t === 'fjord' ? t : 'nordlicht'
} catch (e) {
  document.documentElement.dataset.siteTheme = 'nordlicht'
}
