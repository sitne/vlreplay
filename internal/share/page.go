package share

import "html/template"

// pageTemplate is the spectator's whole viewer: one page, no build step, no
// dependency and no second request beyond the state fetch and the SSE stream.
//
// The drawing code is a small standalone renderer rather than the Web UI's
// app.js: app.js is the WASM viewer's shell (it boots the engine, reads a replay
// URL and owns the whole library UI), so loading it here would ship the replay
// viewer to draw a dozen polylines. This renderer follows the same v2 mark model
// (points, style.dash, style.start/end caps, width, ruler label) that
// internal/tactical defines, which is the shape the session stores.
var pageTemplate = template.Must(template.New("share").Parse(pageHTML))

const pageHTML = `<!doctype html>
<html lang="ja">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>vlreplay 共有ボード</title>
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  html, body { height: 100%; margin: 0; }
  body {
    display: flex; flex-direction: column;
    background: #0b1220; color: #cbd5e1;
    font-family: "Segoe UI", "Yu Gothic UI", "Hiragino Sans", system-ui, sans-serif;
  }
  header {
    display: flex; align-items: baseline; gap: 12px; flex-wrap: wrap;
    padding: 10px 16px; border-bottom: 1px solid #1e293b; background: #0f172a;
  }
  header strong { color: #e2e8f0; font-size: 15px; }
  header span { font-size: 12px; color: #94a3b8; }
  #connection.live { color: #34d399; }
  #connection.down { color: #f59e0b; }
  main { position: relative; flex: 1; min-height: 0; padding: 12px; }
  svg { display: block; width: 100%; height: 100%; background: #0f172a; border-radius: 8px; }
  #empty {
    position: absolute; inset: 0; display: flex; align-items: center;
    justify-content: center; color: #64748b; font-size: 14px;
  }
  #empty[hidden] { display: none; }
  footer { padding: 8px 16px; border-top: 1px solid #1e293b; font-size: 12px; color: #64748b; }
</style>
</head>
<body>
<header>
  <strong>vlreplay 共有ボード</strong>
  <span id="replay"></span>
  <span id="round"></span>
  <span id="updated"></span>
  <span id="connection">接続中…</span>
</header>
<main>
  <svg id="board" xmlns="http://www.w3.org/2000/svg" role="img"
       aria-label="戦術ボード（読み取り専用）" preserveAspectRatio="xMidYMid meet"></svg>
  <p id="empty" hidden>描画はまだありません。</p>
</main>
<footer>読み取り専用 · ホストの操作がそのまま反映されます</footer>
<script>
(function () {
  "use strict";
  var ROOM = {{.Room}};
  var base = "/share/" + encodeURIComponent(ROOM);
  var svg = document.getElementById("board");
  var empty = document.getElementById("empty");
  var replayEl = document.getElementById("replay");
  var roundEl = document.getElementById("round");
  var updatedEl = document.getElementById("updated");
  var connection = document.getElementById("connection");

  function node(name, attrs) {
    var out = document.createElementNS("http://www.w3.org/2000/svg", name);
    if (attrs) {
      for (var key in attrs) {
        if (Object.prototype.hasOwnProperty.call(attrs, key)) {
          out.setAttribute(key, String(attrs[key]));
        }
      }
    }
    return out;
  }

  function pointsAttr(points) {
    return points.map(function (p) { return p[0] + "," + p[1]; }).join(" ");
  }

  // cap draws one line end: the v2 caps are none, arrow, dot and bar
  // (session.Cap*). The arrowhead's size follows the segment length within the
  // same 12–20 world-unit band the native painter uses.
  function cap(group, tip, from, kind, span, color, width) {
    if (!kind || kind === "none") { return; }
    var dx = tip[0] - from[0], dy = tip[1] - from[1];
    var len = Math.sqrt(dx * dx + dy * dy);
    if (!(len > 0)) { return; }
    var ux = dx / len, uy = dy / len;
    if (kind === "arrow") {
      var head = Math.min(20, Math.max(12, span * 0.24));
      var angle = Math.atan2(uy, ux);
      var spread = 27 * Math.PI / 180;
      var notch = head * 0.68;
      var left = [tip[0] - head * Math.cos(angle - spread), tip[1] - head * Math.sin(angle - spread)];
      var right = [tip[0] - head * Math.cos(angle + spread), tip[1] - head * Math.sin(angle + spread)];
      var back = [tip[0] - ux * notch, tip[1] - uy * notch];
      group.appendChild(node("polygon", {
        points: pointsAttr([tip, left, back, right]), fill: color, stroke: "none"
      }));
      return;
    }
    if (kind === "dot") {
      group.appendChild(node("circle", {
        cx: tip[0], cy: tip[1], r: Math.max(2.5, width * 1.3), fill: color, stroke: "none"
      }));
      return;
    }
    if (kind === "bar") {
      var half = Math.max(4, width * 2.2);
      group.appendChild(node("line", {
        x1: tip[0] + uy * half, y1: tip[1] - ux * half,
        x2: tip[0] - uy * half, y2: tip[1] + ux * half
      }));
    }
  }

  // The mark model stores world coordinates in centimetres, and the native
  // painter draws its widths, caps and labels in screen DIPs. The viewer keeps
  // that split: render projects the board into a fixed 1000-unit view box, so a
  // 2.6-wide stroke and a 12–20 unit arrowhead read at the same weight as on
  // the host whatever the board's world extent is.
  var VIEW = 1000;

  function projection(box) {
    var width = Math.max(1, box.maxX - box.minX);
    var height = Math.max(1, box.maxY - box.minY);
    var scale = 900 / Math.max(width, height);
    var offsetX = (VIEW - width * scale) / 2 - box.minX * scale;
    var offsetY = (VIEW - height * scale) / 2 - box.minY * scale;
    return function (point) {
      return [point[0] * scale + offsetX, point[1] * scale + offsetY];
    };
  }

  function drawMark(ann, project) {
    var pts = (ann && ann.points ? ann.points : []).filter(function (p) {
      return isFinite(p[0]) && isFinite(p[1]);
    }).map(project);
    if (!pts.length) { return; }
    var color = ann.color || "#facc15";
    var width = ann.width > 0 ? ann.width : (ann.kind === "arrow" ? 2.8 : 2.6);
    var style = ann.style || {};
    var group = node("g", {
      stroke: color, "stroke-width": width, fill: "none",
      "stroke-linecap": "round", "stroke-linejoin": "round"
    });
    if (style.dash === "dashed") {
      group.setAttribute("stroke-dasharray", "9 6");
    } else if (style.dash === "dotted") {
      group.setAttribute("stroke-dasharray", "2 5");
    } else if (ann.kind === "ruler") {
      group.setAttribute("stroke-dasharray", "6 4");
    }

    if (ann.kind === "ruler" && pts.length >= 2) {
      var start = pts[0], end = pts[pts.length - 1];
      group.appendChild(node("line", { x1: start[0], y1: start[1], x2: end[0], y2: end[1] }));
      if (ann.label) {
        var midX = (start[0] + end[0]) / 2, midY = (start[1] + end[1]) / 2;
        var label = node("text", {
          x: midX, y: midY - 10, fill: color,
          "font-size": 16, "text-anchor": "middle", "paint-order": "stroke",
          stroke: "#0f172a", "stroke-width": 4
        });
        label.textContent = ann.label;
        group.appendChild(label);
      }
      svg.appendChild(group);
      return;
    }

    if (pts.length === 1) {
      group.appendChild(node("circle", {
        cx: pts[0][0], cy: pts[0][1], r: Math.max(2.5, width * 1.3), fill: color, stroke: "none"
      }));
      svg.appendChild(group);
      return;
    }

    group.appendChild(node("polyline", { points: pointsAttr(pts) }));
    var first = pts[0], last = pts[pts.length - 1];
    var span = Math.sqrt(Math.pow(last[0] - first[0], 2) + Math.pow(last[1] - first[1], 2));
    var endCap = style.end || (ann.kind === "arrow" ? "arrow" : "none");
    var startCap = style.start || "none";
    cap(group, first, pts[1], startCap, span, color, width);
    cap(group, last, pts[pts.length - 2], endCap, span, color, width);
    svg.appendChild(group);
  }

  function bounds(anns, toks) {
    var minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
    function pushPt(x, y) {
      if (!isFinite(x) || !isFinite(y)) { return; }
      minX = Math.min(minX, x); minY = Math.min(minY, y);
      maxX = Math.max(maxX, x); maxY = Math.max(maxY, y);
    }
    anns.forEach(function (ann) {
      (ann.points || []).forEach(function (p) { pushPt(p[0], p[1]); });
    });
    (toks || []).forEach(function (t) {
      pushPt(t.x, t.y);
      if (t.shape === "wall" || t.shape === "cone" || t.kind === "wall" || t.kind === "cone") {
        pushPt(t.endX, t.endY);
      }
    });
    if (!isFinite(minX)) { return null; }
    return { minX: minX, minY: minY, maxX: maxX, maxY: maxY };
  }

  function drawToken(tok, project, scale) {
    var col = tok.color || "#38bdf8";
    var p1 = project([tok.x, tok.y]);
    var showRange = tok.showRange !== false;
    var g = node("g", {});
    if (tok.shape === "wall" || tok.kind === "wall") {
      var p2 = project([tok.endX, tok.endY]);
      g.appendChild(node("line", { x1: p1[0], y1: p1[1], x2: p2[0], y2: p2[1], stroke: col, "stroke-width": 5, "stroke-linecap": "round" }));
    } else if ((tok.shape === "cone" || tok.kind === "cone") && showRange) {
      var p2 = project([tok.endX, tok.endY]);
      g.appendChild(node("line", { x1: p1[0], y1: p1[1], x2: p2[0], y2: p2[1], stroke: col, "stroke-width": 2.5, "stroke-dasharray": "6 4" }));
    } else if ((tok.shape === "circle" || tok.kind === "smoke" || tok.kind === "molly") && showRange) {
      var r = Math.max(16, (tok.radiusCm || 400) * scale);
      g.appendChild(node("circle", { cx: p1[0], cy: p1[1], r: r, fill: col, "fill-opacity": 0.22, stroke: col, "stroke-width": 2 }));
    }
    g.appendChild(node("circle", { cx: p1[0], cy: p1[1], r: 14, fill: "#0f172a", stroke: col, "stroke-width": 2.4 }));
    var txt = node("text", { x: p1[0], y: p1[1] + 4, fill: "#f8fafc", "font-size": 11, "text-anchor": "middle" });
    txt.textContent = (tok.label || tok.abilityName || tok.kind || "").slice(0, 4);
    g.appendChild(txt);
    svg.appendChild(g);
  }

  function render(state) {
    while (svg.firstChild) { svg.removeChild(svg.firstChild); }
    var drawings = state.drawings || {};
    var tokensMap = state.tokens || {};
    var stepNames = state.stepNames || {};
    var stepNotes = state.stepNotes || {};
    var key = String(state.round);
    var drawing = drawings[key] || {};
    var anns = drawing.annotations || [];
    var toks = tokensMap[key] || [];

    replayEl.textContent = state.replayId || "";
    var titleText = stepNames[key] || ("ラウンド " + (Number(state.round) + 1));
    if (stepNotes[key]) { titleText += " — " + stepNotes[key]; }
    roundEl.textContent = titleText;
    var at = new Date(state.updatedAt);
    updatedEl.textContent = isNaN(at.getTime()) ? "" : "更新 " + at.toLocaleTimeString();
    document.title = "vlreplay 共有 — " + (stepNames[key] || ("ラウンド " + (Number(state.round) + 1)));
    empty.hidden = anns.length > 0 || toks.length > 0;

    var box = bounds(anns, toks);
    svg.setAttribute("viewBox", "0 0 " + VIEW + " " + VIEW);
    if (!box) {
      return;
    }
    var project = projection(box);
    var scale = 900 / Math.max(Math.max(1, box.maxX - box.minX), Math.max(1, box.maxY - box.minY));
    toks.forEach(function (tok) { drawToken(tok, project, scale); });
    anns.forEach(function (ann) { drawMark(ann, project); });
  }

  function setConnection(text, live) {
    connection.textContent = text;
    connection.className = live ? "live" : (text === "接続中…" ? "" : "down");
  }

  function connect() {
    var source = new EventSource(base + "/events");
    source.addEventListener("state", function (event) {
      try {
        render(JSON.parse(event.data));
        setConnection("ライブ", true);
      } catch (err) {
        setConnection("受信エラー", false);
      }
    });
    source.onerror = function () { setConnection("再接続中…", false); };
  }

  fetch(base + "/state", { cache: "no-store" })
    .then(function (response) {
      if (!response.ok) { throw new Error("state " + response.status); }
      return response.json();
    })
    .then(render)
    .catch(function () { setConnection("読み込みに失敗しました", false); });
  connect();
})();
</script>
</body>
</html>
`
