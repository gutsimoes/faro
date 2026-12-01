"use strict";

var reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");

function cssVar(name) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

// Theme toggle. theme.js already applied the saved choice (dark by default).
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

// Navigation: border once scrolled, and the current section highlighted.
(function () {
  var top = document.querySelector(".top");
  var links = {};
  document.querySelectorAll("nav a").forEach(function (a) {
    links[a.getAttribute("href").slice(1)] = a;
  });
  function onScroll() {
    top.classList.toggle("scrolled", window.scrollY > 8);
  }
  window.addEventListener("scroll", onScroll, { passive: true });
  onScroll();
  if (!("IntersectionObserver" in window)) return;
  var nav = document.querySelector("nav");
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
        var left = a ? a.offsetLeft - nav.offsetLeft - 16 : 0;
        nav.scrollTo({ left: left, behavior: reduceMotion.matches ? "auto" : "smooth" });
      }
    });
  }, { rootMargin: "-45% 0px -50% 0px" });
  Object.keys(links).concat("top").forEach(function (id) {
    var s = document.getElementById(id);
    if (s) io.observe(s);
  });
})();

// Sections fade and slide in once, as they enter the viewport.
(function () {
  var sections = document.querySelectorAll(".reveal");
  if (reduceMotion.matches || !("IntersectionObserver" in window)) {
    sections.forEach(function (s) { s.classList.add("in"); });
    return;
  }
  var io = new IntersectionObserver(function (entries) {
    entries.forEach(function (e) {
      if (e.isIntersecting) {
        e.target.classList.add("in");
        io.unobserve(e.target);
      }
    });
  }, { rootMargin: "0px 0px -12% 0px" });
  sections.forEach(function (s) { io.observe(s); });
})();

// Scroll expand: the demo panel grows to the full width as it scrolls into view.
(function () {
  var section = document.getElementById("demo");
  var panel = section.querySelector(".expand-panel");
  var pending = false;
  function update() {
    pending = false;
    if (reduceMotion.matches) {
      section.style.setProperty("--p", "1");
      return;
    }
    var vh = window.innerHeight;
    var top = panel.getBoundingClientRect().top;
    var p = Math.min(1, Math.max(0, (vh - top) / (vh * 0.75)));
    section.style.setProperty("--p", p.toFixed(3));
  }
  function schedule() {
    if (!pending) {
      pending = true;
      requestAnimationFrame(update);
    }
  }
  window.addEventListener("scroll", schedule, { passive: true });
  window.addEventListener("resize", schedule);
  reduceMotion.addEventListener("change", schedule);
  update();
})();

// Hero: points that link to their nearest neighbors, like a layer of an HNSW graph.
// A query point (the pointer, or a slow wandering one) lights up its k nearest.
(function () {
  var hero = document.querySelector(".hero");
  var canvas = document.getElementById("graph");
  var ctx = canvas.getContext("2d");
  if (!ctx) return;
  var LINKS = 3, K = 5;
  var points = [], w = 0, h = 0, dpr = 1;
  var colors = {};
  var pointer = null;
  var visible = true, running = false, last = 0, t0 = 0;

  function readColors() {
    colors.accent = cssVar("--accent");
    colors.line = cssVar("--line-2");
    colors.dot = cssVar("--muted");
  }

  function seeded(seed) {
    // Small deterministic generator, so the layout is the same on every visit.
    return function () {
      seed = (seed * 1664525 + 1013904223) >>> 0;
      return seed / 4294967296;
    };
  }

  function resize() {
    var rect = canvas.getBoundingClientRect();
    var oldW = w, oldH = h;
    dpr = Math.min(window.devicePixelRatio || 1, 2);
    w = rect.width;
    h = rect.height;
    canvas.width = Math.round(w * dpr);
    canvas.height = Math.round(h * dpr);
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    if (points.length && Math.abs(w - oldW) < 1) {
      // Only the height changed (a phone's address bar): stretch the points instead of starting over.
      points.forEach(function (p) { p.y = p.y * h / oldH; });
      draw(performance.now());
      return;
    }
    var n = Math.round(Math.min(90, Math.max(28, (w * h) / 15000)));
    var rand = seeded(7);
    points = [];
    for (var i = 0; i < n; i++) {
      points.push({
        x: rand() * w, y: rand() * h,
        vx: (rand() - 0.5) * 0.18, vy: (rand() - 0.5) * 0.18,
        r: 1.2 + rand() * 1.6
      });
    }
    draw(performance.now());
  }

  function nearest(x, y, k, skip) {
    var best = [];
    for (var i = 0; i < points.length; i++) {
      if (i === skip) continue;
      var dx = points[i].x - x, dy = points[i].y - y;
      var d = dx * dx + dy * dy;
      if (best.length < k || d < best[best.length - 1].d) {
        best.push({ i: i, d: d });
        best.sort(function (a, b) { return a.d - b.d; });
        if (best.length > k) best.pop();
      }
    }
    return best;
  }

  function query(now) {
    if (pointer) return pointer;
    var t = (now - t0) / 1000;
    // Keep the wandering query away from the text column.
    if (w < 700) return { x: w * (0.5 + 0.38 * Math.cos(t * 0.13)), y: h * (0.88 + 0.05 * Math.sin(t * 0.21)) };
    return { x: w * (0.76 + 0.14 * Math.cos(t * 0.13)), y: h * (0.5 + 0.3 * Math.sin(t * 0.21)) };
  }

  function draw(now) {
    ctx.clearRect(0, 0, w, h);
    ctx.lineWidth = 1;
    ctx.strokeStyle = colors.line;
    ctx.globalAlpha = 0.55;
    ctx.beginPath();
    for (var i = 0; i < points.length; i++) {
      var p = points[i];
      var nb = nearest(p.x, p.y, LINKS, i);
      for (var j = 0; j < nb.length; j++) {
        if (nb[j].i < i) continue;
        var q = points[nb[j].i];
        ctx.moveTo(p.x, p.y);
        ctx.lineTo(q.x, q.y);
      }
    }
    ctx.stroke();

    ctx.globalAlpha = 0.8;
    ctx.fillStyle = colors.dot;
    for (i = 0; i < points.length; i++) {
      ctx.beginPath();
      ctx.arc(points[i].x, points[i].y, points[i].r, 0, Math.PI * 2);
      ctx.fill();
    }

    var qp = query(now);
    var hits = nearest(qp.x, qp.y, K, -1);
    ctx.strokeStyle = colors.accent;
    ctx.fillStyle = colors.accent;
    ctx.lineWidth = 1.4;
    ctx.globalAlpha = 0.9;
    ctx.beginPath();
    hits.forEach(function (hit) {
      ctx.moveTo(qp.x, qp.y);
      ctx.lineTo(points[hit.i].x, points[hit.i].y);
    });
    ctx.stroke();
    ctx.globalAlpha = 1;
    hits.forEach(function (hit) {
      ctx.beginPath();
      ctx.arc(points[hit.i].x, points[hit.i].y, points[hit.i].r + 1.6, 0, Math.PI * 2);
      ctx.fill();
    });
    ctx.beginPath();
    ctx.arc(qp.x, qp.y, 4, 0, Math.PI * 2);
    ctx.fill();
    ctx.globalAlpha = 0.35;
    ctx.beginPath();
    ctx.arc(qp.x, qp.y, 11, 0, Math.PI * 2);
    ctx.lineWidth = 1;
    ctx.stroke();
    ctx.globalAlpha = 1;
  }

  function step(now) {
    if (!running) return;
    requestAnimationFrame(step);
    // About 30 frames per second is enough for slow drift and halves the work.
    if (now - last < 32) return;
    var dt = Math.min(now - last, 64) / 16;
    last = now;
    for (var i = 0; i < points.length; i++) {
      var p = points[i];
      p.x += p.vx * dt;
      p.y += p.vy * dt;
      if (p.x < 0 || p.x > w) p.vx = -p.vx;
      if (p.y < 0 || p.y > h) p.vy = -p.vy;
    }
    draw(now);
  }

  function sync() {
    var should = visible && !document.hidden && !reduceMotion.matches;
    if (should && !running) {
      running = true;
      last = performance.now();
      requestAnimationFrame(step);
    } else if (!should) {
      running = false;
    }
  }

  readColors();
  t0 = performance.now();
  resize();

  var resizeTimer = 0;
  window.addEventListener("resize", function () {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(resize, 150);
  });
  hero.addEventListener("pointermove", function (e) {
    if (e.pointerType !== "mouse") return;
    var rect = canvas.getBoundingClientRect();
    pointer = { x: e.clientX - rect.left, y: e.clientY - rect.top };
    if (!running) draw(performance.now());
  });
  hero.addEventListener("pointerleave", function () {
    pointer = null;
    if (!running) draw(performance.now());
  });
  document.addEventListener("themechange", function () {
    readColors();
    draw(performance.now());
  });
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

// Demo: neighbors precomputed by cmd/sitedata into neighbors.json.
// Everything goes into the page as text nodes; no HTML is built from data.
(function () {
  var form = document.getElementById("demo-form");
  var input = document.getElementById("word");
  var result = document.getElementById("result");
  var status = document.getElementById("status");
  var chips = document.querySelectorAll("button.ex");
  var index = null;
  var data = null;

  function el(tag, cls, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text !== undefined) e.textContent = text;
    return e;
  }

  function message(text, cls) {
    result.replaceChildren(el("p", cls, text));
  }

  function press(word) {
    chips.forEach(function (c) {
      c.setAttribute("aria-pressed", c.textContent === word ? "true" : "false");
    });
  }

  function show(raw) {
    var word = raw.trim().toLowerCase();
    if (!data) return;
    press(word);
    if (word === "") {
      message("Digite uma palavra.", "muted");
      return;
    }
    var i = index.get(word);
    if (i === undefined) {
      var p = el("p", "notice");
      p.append(el("code", "", word), " não está entre as " +
        data.words.length.toLocaleString("en-US") +
        " palavras mais frequentes do text8 que foram pré-calculadas. Tente outra, em inglês e sem acento.");
      result.replaceChildren(p);
      status.textContent = word + " não encontrada";
      return;
    }
    var heading = el("p");
    heading.append("As " + data.neighbors[i].length + " mais parecidas com ", el("strong", "", word),
      " (similaridade de cosseno):");
    var list = el("ol", "neighbors");
    data.neighbors[i].forEach(function (n, r) {
      var li = el("li");
      li.style.animationDelay = r * 35 + "ms";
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
      bar.style.width = Math.max(0, Math.min(1, n[1])) * 100 + "%";
      bar.style.animationDelay = r * 35 + "ms";
      track.append(bar);
      li.append(w, track, el("span", "s", n[1].toFixed(3)));
      list.append(li);
    });
    result.replaceChildren(heading, list);
    status.textContent = data.neighbors[i].length + " vizinhos de " + word;
  }

  form.addEventListener("submit", function (ev) {
    ev.preventDefault();
    show(input.value);
  });
  chips.forEach(function (b) {
    b.addEventListener("click", function () {
      input.value = b.textContent;
      show(b.textContent);
    });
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
