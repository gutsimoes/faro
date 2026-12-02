"use strict";
// Loaded in <head>, before the first paint, so the page never flashes the wrong theme.
// Dark is the default; the only thing kept in localStorage is the visitor's choice.
(function () {
  var t = "dark";
  try {
    var saved = localStorage.getItem("theme");
    if (saved === "light" || saved === "dark") t = saved;
  } catch (e) {}
  document.documentElement.dataset.theme = t;
  document.documentElement.classList.add("js");
})();
