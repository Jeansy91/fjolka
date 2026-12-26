// Apply theme before first paint to avoid a flash of the wrong colours.
(function () {
  var d = document.documentElement;
  var t, m;
  try {
    t = localStorage.getItem("fjolka.theme");
    m = localStorage.getItem("fjolka.mode");
    var l = localStorage.getItem("PARAGLIDE_LOCALE");
    if (l) d.lang = l;
  } catch (e) {
    /* no storage: defaults */
  }
  d.dataset.theme = t === "glut" || t === "fjord" ? t : "nordlicht";
  // The icons follow the theme; nordlicht is what index.html names.
  if (d.dataset.theme !== "nordlicht") {
    var icon = document.querySelector('link[rel="icon"]');
    if (icon) icon.setAttribute("href", "/favicon-" + d.dataset.theme + ".svg");
    var touch = document.querySelector('link[rel="apple-touch-icon"]');
    if (touch) touch.setAttribute("href", "/apple-touch-icon-" + d.dataset.theme + ".png");
  }
  // Only a stored "light" or "dark" is explicit; everything else follows the system.
  var dark = m === "dark" || (m !== "light" && !!window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
  d.dataset.mode = dark ? "dark" : "light";
})();
