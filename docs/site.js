"use strict";

// Everything here builds the page with createElement / createElementNS and textContent.
// No HTML strings are parsed, which the Trusted Types rule in the CSP enforces.

var reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
var wide = window.matchMedia("(min-width: 900px)");
var SVGNS = "http://www.w3.org/2000/svg";

function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

function svg(tag, attrs, parent, text) {
  var e = document.createElementNS(SVGNS, tag);
  for (var k in attrs) e.setAttribute(k, attrs[k]);
  if (text !== undefined) e.textContent = text;
  if (parent) parent.appendChild(e);
  return e;
}

function el(tag, cls, text) {
  var e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

function clamp01(x) { return Math.min(1, Math.max(0, x)); }

// Small deterministic generator, so every drawing is the same on every visit.
function seeded(seed) {
  return function () {
    seed = (seed * 1664525 + 1013904223) >>> 0;
    return seed / 4294967296;
  };
}

// One scroll loop for everything that follows the scroll position.
var scrollJobs = [];
var schedule = (function () {
  var pending = false;
  function run() {
    pending = false;
    scrollJobs.forEach(function (job) { job(); });
  }
  function schedule() {
    if (!pending) {
      pending = true;
      requestAnimationFrame(run);
    }
  }
  window.addEventListener("scroll", schedule, { passive: true });
  window.addEventListener("resize", schedule);
  reduceMotion.addEventListener("change", schedule);
  window.addEventListener("load", schedule);
  return schedule;
})();

// ---------- Theme ----------
(function () {
  var root = document.documentElement;
  var button = document.getElementById("theme");
  function label() {
    button.textContent = root.dataset.theme === "light" ? "tema escuro" : "tema claro";
  }
  button.addEventListener("click", function () {
    var next = root.dataset.theme === "light" ? "dark" : "light";
    root.dataset.theme = next;
    try { localStorage.setItem("theme", next); } catch (e) {}
    label();
    document.dispatchEvent(new Event("themechange"));
  });
  label();
})();

// ---------- Navigation: border once scrolled, current section underlined ----------
(function () {
  var bar = document.querySelector(".nav");
  var nav = document.querySelector("nav");
  var links = {};
  nav.querySelectorAll("a").forEach(function (a) { links[a.getAttribute("href").slice(1)] = a; });
  scrollJobs.push(function () { bar.classList.toggle("scrolled", window.scrollY > 8); });
  if (!("IntersectionObserver" in window)) return;
  var io = new IntersectionObserver(function (entries) {
    entries.forEach(function (e) {
      if (!e.isIntersecting) return;
      // The hero has no link, so reaching it clears the highlight.
      Object.keys(links).forEach(function (id) {
        if (id === e.target.id) links[id].setAttribute("aria-current", "location");
        else links[id].removeAttribute("aria-current");
      });
      if (nav.scrollWidth > nav.clientWidth) {
        var a = links[e.target.id];
        nav.scrollTo({ left: a ? a.offsetLeft - nav.offsetLeft - 16 : 0, behavior: reduceMotion.matches ? "auto" : "smooth" });
      }
    });
  }, { rootMargin: "-45% 0px -50% 0px" });
  Object.keys(links).concat("top").forEach(function (id) {
    var s = document.getElementById(id);
    if (s) io.observe(s);
  });
})();

// ---------- Content slides in as it enters the viewport ----------
(function () {
  if (reduceMotion.matches || !("IntersectionObserver" in window)) return;
  var items = document.querySelectorAll(".title, .lede, .statement .line, .cols-2 p, .figure, .chart-block, .diagram, .pkgs, .team li, .run-grid > *, .hnsw-text > *");
  var io = new IntersectionObserver(function (entries) {
    entries.forEach(function (e) {
      if (e.isIntersecting) {
        e.target.classList.add("in");
        io.unobserve(e.target);
      }
    });
  }, { rootMargin: "0px 0px -10% 0px" });
  items.forEach(function (item) {
    item.classList.add("reveal");
    io.observe(item);
  });
})();

// ---------- Hero: the lighthouse beam sweeping a nearest-neighbor graph ----------
(function () {
  var hero = document.querySelector(".hero");
  var canvas = document.getElementById("graph");
  var lantern = document.getElementById("lantern");
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var LINKS = 3, K = 5, HALF = 0.17;
  var points = [], w = 0, h = 0, ox = 0, oy = 0;
  var colors = {}, pointer = null;
  var visible = true, running = false, last = 0, angle = 2.4;

  function readColors() {
    colors.amber = cssVar("--amber");
    colors.line = cssVar("--line-2");
    colors.dot = cssVar("--muted");
    colors.light = document.documentElement.dataset.theme === "light";
  }

  function origin() {
    var c = canvas.getBoundingClientRect();
    var r = lantern.getBoundingClientRect();
    // The lantern is the circle of the mark: (50, 40) in its 100 x 124 box.
    ox = r.left - c.left + r.width * 0.5;
    oy = r.top - c.top + r.height * (40 / 124);
  }

  function resize() {
    var rect = canvas.getBoundingClientRect();
    var oldW = w, oldH = h;
    var dpr = Math.min(window.devicePixelRatio || 1, 2);
    w = rect.width;
    h = rect.height;
    canvas.width = Math.round(w * dpr);
    canvas.height = Math.round(h * dpr);
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    origin();
    if (points.length && Math.abs(w - oldW) < 1) {
      // Only the height changed (a phone's address bar): stretch instead of starting over.
      points.forEach(function (p) { p.y = p.y * h / oldH; });
    } else {
      var n = Math.round(Math.min(110, Math.max(36, (w * h) / 14000)));
      var rand = seeded(7);
      points = [];
      for (var i = 0; i < n; i++) {
        points.push({ x: rand() * w, y: rand() * h, vx: (rand() - 0.5) * 0.14, vy: (rand() - 0.5) * 0.14, r: 1.1 + rand() * 1.5, lit: 0 });
      }
    }
    draw();
  }

  function nearest(x, y, k, skip) {
    var best = [];
    for (var i = 0; i < points.length; i++) {
      if (i === skip) continue;
      var dx = points[i].x - x, dy = points[i].y - y, d = dx * dx + dy * dy;
      if (best.length < k || d < best[best.length - 1].d) {
        best.push({ i: i, d: d });
        best.sort(function (a, b) { return a.d - b.d; });
        if (best.length > k) best.pop();
      }
    }
    return best;
  }

  function inBeam(p) {
    var a = Math.atan2(p.y - oy, p.x - ox) - angle;
    a = Math.atan2(Math.sin(a), Math.cos(a));
    return Math.abs(a) < HALF;
  }

  function draw() {
    ctx.clearRect(0, 0, w, h);
    var R = Math.hypot(w, h);

    // The beam: a soft wedge from the lantern.
    [[1.5, 0.07], [1, 0.09], [0.6, 0.11]].forEach(function (wedge) {
      var g = ctx.createRadialGradient(ox, oy, 0, ox, oy, R * 0.8);
      g.addColorStop(0, (colors.light ? "rgba(168,86,0," : "rgba(255,178,36,") + wedge[1] * (colors.light ? 1.6 : 2.2) + ")");
      g.addColorStop(1, "rgba(255,178,36,0)");
      ctx.fillStyle = g;
      ctx.beginPath();
      ctx.moveTo(ox, oy);
      ctx.arc(ox, oy, R, angle - HALF * wedge[0], angle + HALF * wedge[0]);
      ctx.closePath();
      ctx.fill();
    });

    for (var i = 0; i < points.length; i++) {
      if (inBeam(points[i])) points[i].lit = 1;
    }

    // Links to the nearest neighbors; links between lit points glow.
    ctx.lineWidth = 1;
    for (i = 0; i < points.length; i++) {
      var p = points[i];
      var nb = nearest(p.x, p.y, LINKS, i);
      for (var j = 0; j < nb.length; j++) {
        if (nb[j].i < i) continue;
        var q = points[nb[j].i];
        var lit = Math.min(p.lit, q.lit);
        ctx.strokeStyle = lit > 0.05 ? colors.amber : colors.line;
        ctx.globalAlpha = lit > 0.05 ? 0.25 + 0.6 * lit : 0.5;
        ctx.beginPath();
        ctx.moveTo(p.x, p.y);
        ctx.lineTo(q.x, q.y);
        ctx.stroke();
      }
    }
    for (i = 0; i < points.length; i++) {
      p = points[i];
      ctx.globalAlpha = 0.75;
      ctx.fillStyle = colors.dot;
      ctx.beginPath();
      ctx.arc(p.x, p.y, p.r, 0, Math.PI * 2);
      ctx.fill();
      if (p.lit > 0.05) {
        ctx.globalAlpha = p.lit;
        ctx.fillStyle = colors.amber;
        ctx.beginPath();
        ctx.arc(p.x, p.y, p.r + 1.5 * p.lit, 0, Math.PI * 2);
        ctx.fill();
      }
    }

    // The pointer is a query: its k nearest light up.
    if (pointer) {
      var hits = nearest(pointer.x, pointer.y, K, -1);
      ctx.globalAlpha = 0.95;
      ctx.strokeStyle = colors.amber;
      ctx.fillStyle = colors.amber;
      ctx.lineWidth = 1.4;
      ctx.beginPath();
      hits.forEach(function (hit) {
        ctx.moveTo(pointer.x, pointer.y);
        ctx.lineTo(points[hit.i].x, points[hit.i].y);
      });
      ctx.stroke();
      hits.forEach(function (hit) {
        ctx.beginPath();
        ctx.arc(points[hit.i].x, points[hit.i].y, points[hit.i].r + 2, 0, Math.PI * 2);
        ctx.fill();
      });
      ctx.beginPath();
      ctx.arc(pointer.x, pointer.y, 4, 0, Math.PI * 2);
      ctx.fill();
    }
    ctx.globalAlpha = 1;
  }

  function step(now) {
    if (!running) return;
    requestAnimationFrame(step);
    // About 30 frames per second is enough for a slow sweep and halves the work.
    if (now - last < 32) return;
    var dt = Math.min(now - last, 64) / 16;
    last = now;
    angle += 0.0042 * dt;
    for (var i = 0; i < points.length; i++) {
      var p = points[i];
      p.x += p.vx * dt;
      p.y += p.vy * dt;
      if (p.x < 0 || p.x > w) p.vx = -p.vx;
      if (p.y < 0 || p.y > h) p.vy = -p.vy;
      p.lit *= Math.pow(0.975, dt);
    }
    draw();
  }

  function sync() {
    var should = visible && !document.hidden && !reduceMotion.matches;
    if (should && !running) {
      running = true;
      last = performance.now();
      requestAnimationFrame(step);
    } else if (!should) {
      running = false;
      if (reduceMotion.matches) draw();
    }
  }

  readColors();
  resize();
  var timer = 0;
  window.addEventListener("resize", function () {
    clearTimeout(timer);
    timer = setTimeout(resize, 150);
  });
  hero.addEventListener("pointermove", function (e) {
    if (e.pointerType !== "mouse") return;
    var rect = canvas.getBoundingClientRect();
    pointer = { x: e.clientX - rect.left, y: e.clientY - rect.top };
    if (!running) draw();
  });
  hero.addEventListener("pointerleave", function () {
    pointer = null;
    if (!running) draw();
  });
  document.addEventListener("themechange", function () { readColors(); draw(); });
  document.addEventListener("visibilitychange", sync);
  reduceMotion.addEventListener("change", sync);
  if ("IntersectionObserver" in window) {
    new IntersectionObserver(function (entries) {
      visible = entries[0].isIntersecting;
      sync();
    }).observe(hero);
  }
  sync();
})();

// Steps that become active when they cross the middle of the viewport.
function observeSteps(steps, onActive) {
  if (!("IntersectionObserver" in window)) return;
  var io = new IntersectionObserver(function (entries) {
    entries.forEach(function (e) {
      if (!e.isIntersecting) return;
      steps.forEach(function (s) { s.classList.toggle("on", s === e.target); });
      onActive(e.target);
    });
  }, { rootMargin: "-45% 0px -50% 0px" });
  steps.forEach(function (s) { io.observe(s); });
}

// ---------- O que é: word -> vector -> points -> neighbors ----------
(function () {
  var box = document.getElementById("what-svg");
  // Values from data/vectors.txt (king) and its real nearest words in neighbors.json.
  var g1 = svg("g", { "class": "g g1" }, box);
  svg("text", { "class": "word", x: 200, y: 222, "text-anchor": "middle" }, g1, "king");

  var g2 = svg("g", { "class": "g g2" }, box);
  var k2 = svg("text", { "class": "word", x: 200, y: 120, "text-anchor": "middle" }, g2, "king");
  k2.style.fontSize = "44px";
  svg("text", { "class": "vec", x: 200, y: 190, "text-anchor": "middle" }, g2, "[ -0.4586, 0.4111, 0.2361,");
  svg("text", { "class": "vec", x: 200, y: 218, "text-anchor": "middle" }, g2, "0.5944, 0.0079, … ]");
  svg("text", { "class": "dim", x: 200, y: 262, "text-anchor": "middle" }, g2, "100 números");

  var g3 = svg("g", { "class": "g g3" }, box);
  var rand = seeded(11);
  for (var i = 0; i < 34; i++) {
    var a = rand() * Math.PI * 2, r = 92 + rand() * 100;
    svg("circle", { "class": "pt", cx: (200 + Math.cos(a) * r).toFixed(1), cy: (200 + Math.sin(a) * r * 0.9).toFixed(1), r: 3 }, g3);
  }
  svg("circle", { "class": "q", cx: 200, cy: 200, r: 6 }, g3);
  svg("text", { "class": "lab", x: 212, y: 196 }, g3, "king");

  var g4 = svg("g", { "class": "g g4" }, box);
  svg("circle", { "class": "ring", cx: 200, cy: 200, r: 78 }, g4);
  [["prince", 0.732, -2.4], ["canute", 0.720, -0.7], ["haakon", 0.705, 0.9], ["vii", 0.697, 2.3]].forEach(function (n) {
    var rr = 40 + (1 - n[1]) * 110;
    var x = 200 + Math.cos(n[2]) * rr, y = 200 + Math.sin(n[2]) * rr;
    svg("line", { "class": "ln", x1: 200, y1: 200, x2: x.toFixed(1), y2: y.toFixed(1) }, g4);
    svg("circle", { "class": "nb", cx: x.toFixed(1), cy: y.toFixed(1), r: 4.5 }, g4);
    var right = Math.cos(n[2]) >= 0;
    svg("text", { "class": "lab", x: (x + (right ? 9 : -9)).toFixed(1), y: (y + 4).toFixed(1), "text-anchor": right ? "start" : "end" }, g4, n[0] + " " + n[1].toFixed(3));
  });

  var steps = Array.prototype.slice.call(document.querySelectorAll(".step"));
  observeSteps(steps, function (s) { box.setAttribute("data-stage", s.dataset.stage); });
})();

// ---------- Por que Go: the code of the current step, pinned on the right ----------
(function () {
  var stage = document.querySelector(".code-stage");
  var steps = Array.prototype.slice.call(document.querySelectorAll(".go-step"));
  var codes = steps.map(function (s) { return s.querySelector(".code"); });
  var active = 0;
  function layout() {
    codes.forEach(function (c, i) {
      if (wide.matches) stage.appendChild(c);
      else steps[i].appendChild(c);
      c.classList.toggle("on", i === active);
    });
  }
  observeSteps(steps, function (s) {
    active = Number(s.dataset.code);
    codes.forEach(function (c, i) { c.classList.toggle("on", i === active); });
  });
  wide.addEventListener("change", layout);
  layout();
})();

// ---------- HNSW: three layers, a query descending greedily ----------
(function () {
  var box = document.getElementById("hnsw-svg");
  var section = document.getElementById("hnsw");
  var stageFig = document.querySelector(".hnsw-stage");
  var rand = seeded(5);
  var N = 30, base = [];
  for (var i = 0; i < N; i++) base.push({ u: 0.06 + rand() * 0.88, v: 0.1 + rand() * 0.8 });
  var layers = [
    { y: 92, name: "camada 2", nodes: [0, 1, 2, 3] },
    { y: 280, name: "camada 1", nodes: [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10] },
    { y: 468, name: "camada 0", nodes: base.map(function (_, i) { return i; }) }
  ];
  function pos(n, layer) {
    var b = base[n];
    return { x: 100 - 80 * b.v + b.u * 400, y: layer.y - 48 + b.v * 96 };
  }
  var q = { u: 0.78, v: 0.72 };
  function qd(n) { var b = base[n]; return (b.u - q.u) * (b.u - q.u) + (b.v - q.v) * (b.v - q.v); }
  function d2(a, b) { return (base[a].u - base[b].u) * (base[a].u - base[b].u) + (base[a].v - base[b].v) * (base[a].v - base[b].v); }

  var adj = layers.map(function (layer) {
    var links = {};
    layer.nodes.forEach(function (n) {
      links[n] = layer.nodes.filter(function (m) { return m !== n; })
        .sort(function (a, b) { return d2(n, a) - d2(n, b); }).slice(0, 3);
    });
    layer.nodes.forEach(function (n) {
      links[n].forEach(function (m) { if (links[m].indexOf(n) < 0) links[m].push(n); });
    });
    return links;
  });

  layers.forEach(function (layer, li) {
    var yc = layer.y;
    svg("polygon", { "class": "plane", points: [100, yc - 48, 500, yc - 48, 420, yc + 48, 20, yc + 48].join(" ") }, box);
    svg("text", { "class": "lname", x: 500, y: yc - 56, "text-anchor": "end" }, box, layer.name);
    layer.nodes.forEach(function (n) {
      adj[li][n].forEach(function (m) {
        if (m < n) return;
        var a = pos(n, layer), b = pos(m, layer);
        svg("line", { "class": "edge", x1: a.x.toFixed(1), y1: a.y.toFixed(1), x2: b.x.toFixed(1), y2: b.y.toFixed(1) }, box);
      });
    });
    layer.nodes.forEach(function (n) {
      var p = pos(n, layer);
      svg("circle", { "class": "node", cx: p.x.toFixed(1), cy: p.y.toFixed(1), r: li === 2 ? 3 : 4 }, box);
    });
  });

  // Greedy search: in each layer move to a closer neighbor until none is closer, then drop.
  var cur = 0, path = [];
  layers.forEach(function (layer, li) {
    path.push({ p: pos(cur, layer) });
    for (;;) {
      var next = adj[li][cur].reduce(function (best, m) { return qd(m) < qd(best) ? m : best; }, cur);
      if (next === cur) break;
      cur = next;
      path.push({ p: pos(cur, layer) });
    }
  });
  var d = path.map(function (s, i) { return (i ? "L" : "M") + s.p.x.toFixed(1) + " " + s.p.y.toFixed(1); }).join(" ");
  var line = svg("path", { "class": "path", d: d }, box);
  var length = line.getTotalLength();
  line.style.strokeDasharray = length + " " + length;

  var qp = { x: 100 - 80 * q.v + q.u * 400, y: layers[2].y - 48 + q.v * 96 };
  svg("circle", { "class": "qglow", cx: qp.x.toFixed(1), cy: qp.y.toFixed(1), r: 26 }, box);
  svg("circle", { "class": "qdot", cx: qp.x.toFixed(1), cy: qp.y.toFixed(1), r: 3.5 }, box);
  function sd(n) { var p = pos(n, layers[2]); return (p.x - qp.x) * (p.x - qp.x) + (p.y - qp.y) * (p.y - qp.y); }
  var hits = layers[2].nodes.slice().sort(function (a, b) { return sd(a) - sd(b); }).slice(0, 3).map(function (n) {
    var p = pos(n, layers[2]);
    return svg("circle", { "class": "hit", cx: p.x.toFixed(1), cy: p.y.toFixed(1), r: 6 }, box);
  });
  var start = path[0].p;
  svg("text", { "class": "lname", x: start.x.toFixed(1), y: (start.y - 16).toFixed(1), "text-anchor": "middle" }, box, "entrada");
  var qdot = svg("circle", { "class": "qdot", cx: start.x.toFixed(1), cy: start.y.toFixed(1), r: 7 }, box);

  function update() {
    var p;
    if (reduceMotion.matches) {
      p = 1;
    } else if (wide.matches) {
      var r = section.getBoundingClientRect(), vh = window.innerHeight;
      p = clamp01((vh * 0.55 - r.top) / (r.height - vh));
    } else {
      var s = stageFig.getBoundingClientRect();
      p = clamp01((window.innerHeight * 0.85 - s.top) / (s.height * 0.9));
    }
    line.style.strokeDashoffset = String(length * (1 - p));
    var at = line.getPointAtLength(length * p);
    qdot.setAttribute("cx", at.x.toFixed(1));
    qdot.setAttribute("cy", at.y.toFixed(1));
    hits.forEach(function (h) { h.style.opacity = p > 0.97 ? "1" : "0"; });
  }
  scrollJobs.push(update);
  update();
})();

// ---------- Big numbers count up to their value once ----------
(function () {
  if (reduceMotion.matches || !("IntersectionObserver" in window)) return;
  var io = new IntersectionObserver(function (entries) {
    entries.forEach(function (e) {
      if (!e.isIntersecting) return;
      io.unobserve(e.target);
      var node = e.target, final = node.textContent;
      var to = Number(node.dataset.count), dec = Number(node.dataset.dec), suffix = node.dataset.suffix;
      var t0 = performance.now(), dur = 1200;
      (function tick(now) {
        var t = clamp01((now - t0) / dur), eased = 1 - Math.pow(1 - t, 3);
        node.textContent = t < 1 ? (to * eased).toFixed(dec) + suffix : final;
        if (t < 1) requestAnimationFrame(tick);
      })(t0);
    });
  }, { threshold: 0.6 });
  document.querySelectorAll(".display[data-count]").forEach(function (n) { io.observe(n); });
})();

// ---------- Bar charts drawn from the tables below them ----------
(function () {
  function num(text) { return parseFloat(text.replace(/,/g, "")); }
  function cellText(row, i) { return row.cells[i].textContent.trim(); }

  document.querySelectorAll(".chart").forEach(function (fig) {
    var table = document.getElementById(fig.dataset.table);
    var rows = Array.prototype.slice.call(table.tBodies[0].rows);
    var head = table.tHead.rows[0];
    var items = [];
    if (fig.dataset.cols) {
      var row = rows[Number(fig.dataset.row)];
      var cols = fig.dataset.cols.split(",").map(Number);
      cols.forEach(function (c, i) {
        items.push({ label: head.cells[c].textContent.trim(), value: num(cellText(row, c)), text: cellText(row, c), lit: i === cols.length - 1 });
      });
    } else if (fig.dataset.pair) {
      var pair = fig.dataset.pair.split(",").map(Number);
      var labels = fig.dataset.label.split(",").map(Number);
      rows.forEach(function (r) {
        var label = labels.map(function (c) { return cellText(r, c); }).join(" · ");
        items.push({ label: label + " · antes", value: num(cellText(r, pair[0])), text: cellText(r, pair[0]), lit: false });
        items.push({ label: "depois", value: num(cellText(r, pair[1])), text: cellText(r, pair[1]), lit: true, tight: true });
      });
    } else {
      var lab = fig.dataset.label.split(",").map(Number), v = Number(fig.dataset.value);
      var note = fig.dataset.note ? Number(fig.dataset.note) : -1;
      rows.forEach(function (r) {
        items.push({
          label: (fig.dataset.labelPrefix || "") + lab.map(function (c) { return cellText(r, c); }).join(" · "),
          value: num(cellText(r, v)),
          text: cellText(r, v) + (note >= 0 ? "   " + cellText(r, note) : ""),
          lit: true
        });
      });
    }
    if (fig.dataset.lit) {
      items.forEach(function (it, i) { it.lit = i === Number(fig.dataset.lit); });
    }
    var max = Math.max.apply(null, items.map(function (it) { return it.value; }));
    function draw() {
    var W = Math.max(260, fig.clientWidth), barMax = W - 150, y = 26;
    var box = svg("svg", { "aria-hidden": "true" });
    svg("text", { "class": "ct", x: 0, y: 12 }, box, fig.dataset.title);
    items.forEach(function (it) {
      if (!it.tight) y += 14;
      svg("text", { "class": "cl", x: 0, y: y + 12 }, box, it.label);
      y += 18;
      var bw = Math.max(2, barMax * it.value / max);
      svg("rect", { "class": it.lit ? "cb" : "cb dim", x: 0, y: y, width: bw.toFixed(1), height: 12 }, box);
      svg("text", { "class": "cv", x: (bw + 8).toFixed(1), y: y + 11 }, box, it.text);
      y += 16;
    });
    box.setAttribute("viewBox", "0 0 " + W + " " + (y + 4));
    box.setAttribute("width", W);
    box.setAttribute("height", y + 4);
    fig.replaceChildren(box);
    }
    draw();
    if ("ResizeObserver" in window) {
      var lastW = fig.clientWidth;
      new ResizeObserver(function () {
        if (Math.abs(fig.clientWidth - lastW) > 1) { lastW = fig.clientWidth; draw(); }
      }).observe(fig);
    }
  });

  var charts = document.querySelectorAll(".chart");
  if (reduceMotion.matches || !("IntersectionObserver" in window)) {
    charts.forEach(function (c) { c.classList.add("in"); });
    return;
  }
  var io = new IntersectionObserver(function (entries) {
    entries.forEach(function (e) {
      if (e.isIntersecting) { e.target.classList.add("in"); io.unobserve(e.target); }
    });
  }, { rootMargin: "0px 0px -15% 0px" });
  charts.forEach(function (c) { io.observe(c); });
})();

// ---------- Demo panel opens to full bleed as it scrolls in ----------
(function () {
  var section = document.getElementById("demo");
  var panel = section.querySelector(".expand-panel");
  scrollJobs.push(function () {
    if (reduceMotion.matches) { section.style.setProperty("--p", "1"); return; }
    var vh = window.innerHeight, top = panel.getBoundingClientRect().top;
    section.style.setProperty("--p", clamp01((vh - top) / (vh * 0.8)).toFixed(3));
  });
})();

// ---------- Timeline: sideways on wide screens, driven by the page scroll ----------
(function () {
  var section = document.getElementById("desenvolvimento");
  var pin = section.querySelector(".dev-pin");
  var track = section.querySelector(".timeline");
  var runway = document.createElement("div");
  section.insertBefore(runway, pin);
  runway.appendChild(pin);
  var dist = 0;
  function layout() {
    var on = wide.matches && !reduceMotion.matches;
    section.classList.toggle("horizontal", on);
    track.style.transform = "";
    if (!on) { runway.style.height = ""; dist = 0; return; }
    var pad = parseFloat(getComputedStyle(pin).paddingLeft) || 0;
    dist = Math.max(0, track.scrollWidth - (pin.clientWidth - 2 * pad));
    runway.style.height = (pin.offsetHeight + dist) + "px";
    schedule();
  }
  scrollJobs.push(function () {
    if (!dist) return;
    var navH = document.querySelector(".nav").offsetHeight;
    var p = clamp01((navH - runway.getBoundingClientRect().top) / dist);
    track.style.transform = "translateX(" + (-p * dist).toFixed(1) + "px)";
  });
  wide.addEventListener("change", layout);
  reduceMotion.addEventListener("change", layout);
  window.addEventListener("resize", layout);
  layout();
})();

// ---------- Demo: neighbors precomputed by cmd/sitedata into neighbors.json ----------
(function () {
  var form = document.getElementById("demo-form");
  var input = document.getElementById("word");
  var result = document.getElementById("result");
  var status = document.getElementById("status");
  var radial = document.getElementById("radial");
  var chips = document.querySelectorAll("button.ex");
  var index = null, data = null;

  function message(text, cls) { result.replaceChildren(el("p", cls, text)); }

  function press(word) {
    chips.forEach(function (c) { c.setAttribute("aria-pressed", c.textContent === word ? "true" : "false"); });
  }

  function drawRadial(word, list) {
    radial.replaceChildren();
    var c = 210;
    [70, 130, 190].forEach(function (r) { svg("circle", { "class": "ring", cx: c, cy: c, r: r }, radial); });
    var maxd = Math.max.apply(null, list.map(function (n) { return 1 - n[1]; }));
    list.forEach(function (n, i) {
      var a = -Math.PI / 2 + i * (2 * Math.PI / list.length);
      var r = Math.max(56, 150 * (1 - n[1]) / maxd);
      var x = c + Math.cos(a) * r, y = c + Math.sin(a) * r;
      svg("line", { "class": "spoke", x1: c, y1: c, x2: x.toFixed(1), y2: y.toFixed(1) }, radial);
      svg("circle", { "class": "dot", cx: x.toFixed(1), cy: y.toFixed(1), r: 4 }, radial);
      var right = Math.cos(a) > 0.2, left = Math.cos(a) < -0.2;
      var anchor = right ? "start" : left ? "end" : "middle";
      var tx = x + (right ? 9 : left ? -9 : 0);
      var ty = right || left ? y + 4 : y + (Math.sin(a) < 0 ? -22 : 18);
      svg("text", { "class": "wtext", x: tx.toFixed(1), y: ty.toFixed(1), "text-anchor": anchor }, radial, n[0]);
      svg("text", { "class": "stext", x: tx.toFixed(1), y: (ty + 13).toFixed(1), "text-anchor": anchor }, radial, n[1].toFixed(3));
    });
    svg("circle", { "class": "center", cx: c, cy: c, r: 40 }, radial);
    var t = svg("text", { "class": "ctext", x: c, y: c + 7 }, radial, word.length > 9 ? word.slice(0, 8) + "…" : word);
    if (word.length > 6) t.style.fontSize = "15px";
  }

  function show(raw) {
    var word = raw.trim().toLowerCase();
    if (!data) return;
    press(word);
    if (word === "") { message("Digite uma palavra.", "muted"); return; }
    var i = index.get(word);
    if (i === undefined) {
      var p = el("p", "notice");
      p.append(el("code", "", word), " não está entre as " + data.words.length.toLocaleString("en-US") +
        " palavras mais frequentes do text8 que foram pré-calculadas. Tente outra, em inglês e sem acento.");
      result.replaceChildren(p);
      status.textContent = word + " não encontrada";
      return;
    }
    var list = data.neighbors[i];
    var heading = el("p");
    heading.append("As " + list.length + " mais parecidas com ", el("strong", "", word), " (similaridade de cosseno):");
    var ol = el("ol", "neighbors");
    list.forEach(function (n, r) {
      var li = el("li");
      li.append(el("span", "rank", String(r + 1)));
      var w;
      if (index.has(n[0])) {
        w = el("button", "w", n[0]);
        w.type = "button";
        w.title = "ver os vizinhos de " + n[0];
        w.addEventListener("click", function () { input.value = n[0]; show(n[0]); input.focus(); });
      } else {
        w = el("span", "w", n[0]);
      }
      var track = el("span", "track");
      track.setAttribute("aria-hidden", "true");
      var bar = el("span", "bar");
      bar.style.width = clamp01(n[1]) * 100 + "%";
      bar.style.animationDelay = r * 35 + "ms";
      track.append(bar);
      li.append(w, track, el("span", "s", n[1].toFixed(3)));
      ol.append(li);
    });
    result.replaceChildren(heading, ol);
    drawRadial(word, list);
    status.textContent = list.length + " vizinhos de " + word;
  }

  form.addEventListener("submit", function (ev) { ev.preventDefault(); show(input.value); });
  chips.forEach(function (b) {
    b.addEventListener("click", function () { input.value = b.textContent; show(b.textContent); });
  });

  fetch("neighbors.json")
    .then(function (r) {
      if (!r.ok) throw new Error("HTTP " + r.status);
      return r.json();
    })
    .then(function (d) {
      data = d;
      index = new Map();
      var options = document.createDocumentFragment();
      d.words.forEach(function (w, i) {
        index.set(w, i);
        var o = document.createElement("option");
        o.value = w;
        options.append(o);
      });
      document.getElementById("words").append(options);
      input.value = "king";
      show("king");
    })
    .catch(function (err) {
      message("Não foi possível carregar neighbors.json (" + err.message +
        "). Se abriu o arquivo direto do disco, sirva a pasta docs/ com um servidor estático.", "notice");
    });
})();
