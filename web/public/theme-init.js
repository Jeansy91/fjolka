// Apply theme before first paint to avoid a flash of the wrong colours.
(function () {
  var d = document.documentElement;
  try {
    var t = localStorage.getItem("fjolka.theme");
    var m = localStorage.getItem("fjolka.mode");
    d.dataset.theme = t === "glut" || t === "fjord" ? t : "nordlicht";
    var dark = m === "dark" || (m === "system" && !!window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
    d.dataset.mode = dark ? "dark" : "light";
    var l = localStorage.getItem("PARAGLIDE_LOCALE");
    if (l) d.lang = l;
  } catch (e) {
    d.dataset.theme = "nordlicht";
    d.dataset.mode = "light";
  }
})();
