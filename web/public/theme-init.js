// Apply theme before first paint to avoid a flash of the wrong colours.
(function () {
  var d = document.documentElement;
  try {
    var t = localStorage.getItem("fjolka.theme");
    var m = localStorage.getItem("fjolka.mode");
    d.dataset.theme = t === "glut" || t === "fjord" ? t : "nordlicht";
    d.dataset.mode = m === "dark" ? "dark" : "light";
    var l = localStorage.getItem("PARAGLIDE_LOCALE");
    if (l) d.lang = l;
  } catch (e) {
    d.dataset.theme = "nordlicht";
    d.dataset.mode = "light";
  }
})();
