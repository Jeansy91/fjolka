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
  // Only a stored "light" or "dark" is explicit; everything else follows the system.
  var dark = m === "dark" || (m !== "light" && !!window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
  d.dataset.mode = dark ? "dark" : "light";
})();
