(() => {
  'use strict';

  const state = {
    meta: null,
    replays: [],
    bundle: null,
    replayItem: null,
    tMs: 0,
    roundIdx: 0,
    playing: false,
    speed: 1,
    lastRaf: 0,
    rotationDeg: 0,
    zoom: 1,
    panX: 0,
    panY: 0,
    focusedSlot: -1,
    tool: 'pan',
    // The native タクティカル palette (internal/nativeui/drawing.go): #facc15 黄,
    // #38bdf8 シアン, #ef4444 赤, #ffffff 白; the default stroke is the yellow.
    drawColor: '#facc15',
    showNames: true,
    showVision: true,
    showCalls: true,
    customNames: {},
    drawingsByRound: {},
    rulersByRound: {},
    // Per-round undo/redo snapshots ({drawings, ruler}), like the native
    // drawingHistory: a destructive 全消去 is one undoable step that restores
    // the ruler as well. MAX_DRAW_HISTORY mirrors the native MAX_HISTORY.
    historyByRound: {},
    redoByRound: {},
    draftStroke: null,
    notes: [],
    session: null,
    sessionLoadedOK: false, // P1-5 guard: never overwrite server session if GET failed
    mapImg: null,
    agentImgs: {},
    loadedMovements: new Set(),
    dragging: false,
    dragLast: null,
    // Pan-tool selection (W-05/W-11): the drawing under the pointer, the drag
    // that moves it, and the eraser's hover/erase gesture. All are screen-space
    // hit tests over the round's world-space drawings, mirroring the native
    // pointerHandlers (drawTolerance 11 DIPs, 10 cm move threshold).
    selectedDrawing: null,
    move: null,
    erasing: false,
    erasePushed: false,
    eraseHover: null,
    killSides: {},
    lastFrameState: null,
    cardEls: new Map(),
    // W-22 library management state: the source filter chip, the row whose
    // inline rename editor is open, the row whose two-step delete is armed, and
    // the element the list should focus after its next re-render (so rename,
    // delete and filter keep keyboard focus where the user left it).
    pickerFilter: '',
    pickerRenaming: '',
    pickerConfirmDelete: '',
    pickerFocus: null,
    // The VOD analysis form and the shared ingest job list. Polling is only
    // scheduled while the dialog is open and a job is queued/running; the list
    // itself is the same GET /api/ingest/jobs snapshot the native ジョブ一覧
    // renders, so the two UIs never disagree about a job's state.
    ingestJobs: [],
    vodSubmitting: false,
    vodCancelling: '',
  };

  const $ = (id) => document.getElementById(id);
  const canvas = $('replayCanvas');
  const MAX_DRAW_HISTORY = 50;
  // Native thresholds (internal/nativeui/drawing.go).
  const DRAW_TOLERANCE_PX = 11;
  const SELECTION_MOVE_MIN_CM = 10;
  const PEN_MIN_SEGMENT_CM = 45;
  const STROKE_MIN_LENGTH_CM = 40;
  const RULER_MIN_LENGTH_CM = 25;

  // ---- small utilities ---------------------------------------------------

  function esc(value) {
    const d = document.createElement('div');
    d.textContent = value == null ? '' : String(value);
    return d.innerHTML;
  }

  // announce queues a state change for the polite live region, mirroring the
  // native shell_a11y announce queue: one message at a time, drained after the
  // render, so a burst of state changes does not garble the screen reader.
  const announceQueue = [];
  let announceScheduled = false;
  function announce(msg) {
    if (!msg) return;
    announceQueue.push(String(msg));
    if (!announceScheduled) {
      announceScheduled = true;
      setTimeout(drainAnnouncements, 40);
    }
  }
  function drainAnnouncements() {
    announceScheduled = false;
    const el = $('srAnnouncer');
    if (!el) return;
    const msg = announceQueue.shift();
    if (msg === undefined) return;
    el.textContent = msg;
    if (announceQueue.length) {
      announceScheduled = true;
      setTimeout(drainAnnouncements, 40);
    }
  }

  // The source vocabulary the native UI uses (nativeui/library.go's sourceBadge):
  // the stored source is "vlrr"/"v2t", but the badge reads VRF/VOD in both
  // viewers, so the same replay does not change its label between the two.
  const SOURCE_BADGE_LABELS = { vlrr: 'VRF', v2t: 'VOD', imported: 'インポート' };
  function sourceBadgeLabel(source) {
    const key = source || 'vlrr';
    return SOURCE_BADGE_LABELS[key] || String(key).toUpperCase();
  }

  function showToast(msg) {
    const el = $('toast');
    // Show first, then set the text: a live region announces a text change in a
    // visible element, not one that was display:none when the text arrived.
    el.classList.add('show');
    el.textContent = msg;
    clearTimeout(showToast._t);
    showToast._t = setTimeout(() => el.classList.remove('show'), 2600);
  }

  function fmtTime(ms) {
    const s = Math.max(0, Math.floor(ms / 1000));
    return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  }

  // ---- canvas sizing -----------------------------------------------------

  // resizeCanvas sizes the canvas backing store from the stage box, not from
  // the window: the inspector (230 px) and the drawer (300 px) shrink the stage
  // while they are open, and a stale backing store makes the renderer's
  // viewport (canvas.width / dpr) disagree with the CSS box the pointer is
  // measured in, so the rendered map and screenToWorld diverge (W-03).
  function resizeCanvas() {
    const stage = $('mapStage');
    if (!stage) return;
    const rect = stage.getBoundingClientRect();
    const dpr = window.devicePixelRatio || 1;
    const width = Math.max(1, Math.floor(rect.width * dpr));
    const height = Math.max(1, Math.floor(rect.height * dpr));
    if (canvas.width !== width) canvas.width = width;
    if (canvas.height !== height) canvas.height = height;
  }

  // observeStageSize reacts to any stage-box change (panel toggles, layout,
  // window resize, zoom) rather than only to window.resize.
  function observeStageSize() {
    const stage = $('mapStage');
    if (!stage) return;
    if (typeof ResizeObserver === 'function') {
      new ResizeObserver(() => resizeCanvas()).observe(stage);
    } else {
      window.addEventListener('resize', resizeCanvas);
    }
  }

  // observeDockHeight publishes the dock's real height so the toast can sit
  // above the transport controls at every breakpoint (W-15).
  function observeDockHeight() {
    const dock = document.querySelector('.pg-dock');
    if (!dock) return;
    const apply = () => {
      document.documentElement.style.setProperty('--dock-h', `${Math.round(dock.getBoundingClientRect().height)}px`);
    };
    if (typeof ResizeObserver === 'function') {
      new ResizeObserver(apply).observe(dock);
    }
    apply();
  }

  async function bootWASM() {
    const go = new Go();
    const resp = await fetch('/vlreplay.wasm');
    const bytes = await resp.arrayBuffer();
    const inst = await WebAssembly.instantiate(bytes, go.importObject);
    await new Promise((resolve) => {
      window.onVLReplayWASMReady = resolve;
      go.run(inst.instance);
    });
  }

  async function loadMetadata() {
    const resp = await fetch('/api/assets/metadata');
    if (!resp.ok) return;
    const text = await resp.text();
    state.meta = JSON.parse(text);
    window.VLReplayWASM.setMetadata(text);
    if (state.meta && state.meta.agentsByUuid) {
      for (const [uuid, ag] of Object.entries(state.meta.agentsByUuid)) {
        if (ag.iconPath) {
          const img = new Image();
          img.src = ag.iconPath;
          state.agentImgs[uuid.toLowerCase()] = img;
        }
      }
    }
  }

  async function refreshReplays() {
    const resp = await fetch('/api/replays');
    if (!resp.ok) return;
    const data = await resp.json();
    state.replays = Array.isArray(data) ? data : (data.replays || []);
    renderPickerList();
  }

  function resetCards() {
    state.cardEls.clear();
    $('teamDefRow').innerHTML = '';
    $('teamAtkRow').innerHTML = '';
  }

  // openSeq guards the whole open: every await in openReplay checks it, so a
  // slow response for a replay the user has already switched away from cannot
  // install its bundle, session or drawings on top of the newer one (which used
  // to save replay A's drawings into replay B's session).
  let openSeq = 0;

  async function openReplay(id, targetRound, targetTMs) {
    const seq = ++openSeq;
    $('bootMsg').textContent = 'リプレイを読み込み中…';
    const resp = await fetch(`/api/replays/${encodeURIComponent(id)}`);
    if (seq !== openSeq) return;
    if (!resp.ok) {
      showToast('リプレイの読み込みに失敗しました');
      announce('リプレイの読み込みに失敗しました');
      return;
    }
    // The API returns the replay as {id, source, rawJson, movementBase}; the
    // WASM loader wants the raw bundle/document itself.
    const envelope = JSON.parse(await resp.text());
    if (seq !== openSeq) return;
    const document = envelope && envelope.rawJson !== undefined ? envelope.rawJson : envelope;
    const rawText = typeof document === 'string' ? document : JSON.stringify(document);
    const item = state.replays.find((r) => r.id === id) || { id, source: envelope.source || 'vlrr', title: id };
    const resStr = window.VLReplayWASM.loadReplay(id, item.source || 'vlrr', rawText);
    if (typeof resStr !== 'string') {
      showToast(`読み込みエラー: ${resStr && resStr.error ? resStr.error : '不明'}`);
      return;
    }
    const summary = JSON.parse(resStr);
    state.bundle = summary;
    state.replayItem = item;
    state.loadedMovements.clear();
    state.playing = false;
    state.focusedSlot = -1;
    state.zoom = 1;
    state.panX = 0;
    state.panY = 0;
    state.rotationDeg = 0;
    state.customNames = Object.assign({}, summary.defaultCustomNames || {});
    state.drawingsByRound = {};
    state.rulersByRound = {};
    state.historyByRound = {};
    state.redoByRound = {};
    state.notes = [];
    state.session = null;
    state.sessionLoadedOK = false;
    state.selectedDrawing = null;
    state.move = null;
    state.erasing = false;
    state.eraseHover = null;
    state.killSides = {};
    state.lastFrameState = null;
    state.draftStroke = null;
    resetCards();
    $('sessionWarn').style.display = 'none';

    if (summary.mapImageURL || summary.mapImageUrl) {
      const img = new Image();
      img.src = summary.mapImageUrl || summary.mapImageURL;
      state.mapImg = img;
    } else {
      state.mapImg = null;
    }

    // Load session safely (P1-5: never arm autosave if GET fails). The API uses
    // /api/sessions/{id}; a round's drawings are {annotations, ruler} objects,
    // and notes are NoteAnnotation values, not a "notes" array.
    try {
      const sResp = await fetch(`/api/sessions/${encodeURIComponent(id)}`);
      if (seq !== openSeq) return;
      if (sResp.ok) {
        const sData = await sResp.json();
        if (seq !== openSeq) return;
        state.sessionLoadedOK = true;
        state.session = sData || {};
        if (sData && sData.drawings) {
          for (const [round, drawing] of Object.entries(sData.drawings)) {
            const annotations = Array.isArray(drawing)
              ? drawing
              : (drawing && Array.isArray(drawing.annotations) ? drawing.annotations : []);
            state.drawingsByRound[round] = annotations.slice();
            if (drawing && drawing.ruler && drawing.ruler.start && drawing.ruler.end) {
              state.rulersByRound[round] = drawing.ruler;
            }
          }
        }
        if (sData && Array.isArray(sData.annotations)) {
          state.notes = sData.annotations.map((n) => ({
            id: n.id,
            tMs: Number(n.timeMs) || 0,
            round: Math.max(0, (Number(n.roundNum) || 1) - 1),
            text: n.text || '',
            tags: n.tags || [],
          }));
        }
        if (sData && sData.customNames) Object.assign(state.customNames, sData.customNames);
      } else {
        $('sessionWarn').textContent = 'セッション取得失敗のため自動保存を停止しています';
        $('sessionWarn').style.display = 'block';
      }
    } catch {
      $('sessionWarn').textContent = 'オフラインのため自動保存を停止しています';
      $('sessionWarn').style.display = 'block';
    }

    // Update top bar & warnings
    if (seq !== openSeq) return;
    $('replayTitle').textContent = item.customTitle || item.title || summary.mapName || id;
    $('replayTitle').title = $('replayTitle').textContent;
    const badge = $('srcBadge');
    const prov = summary.provenance;
    if (prov && prov.badgeLabel) {
      badge.textContent = prov.badgeLabel;
      badge.className = `pg-badge src-${item.source || 'vlrr'}`;
      if (prov.badgeColorHex) {
        badge.style.color = prov.badgeColorHex;
        badge.style.borderColor = prov.badgeColorHex;
      }
      badge.title = summary.provenanceTooltip || prov.summaryJp || '';
      badge.setAttribute('aria-label', `ソース: ${prov.badgeLabel} ${badge.title}`);
    } else {
      badge.textContent = sourceBadgeLabel(item.source);
      badge.className = `pg-badge src-${item.source || 'vlrr'}`;
      badge.style.color = '';
      badge.style.borderColor = '';
      badge.title = '';
    }

    const warnEl = $('warnBanner');
    if (summary.warnings && summary.warnings.length > 0) {
      warnEl.textContent = `⚠ ${summary.warnings.join(' / ')}`;
      warnEl.classList.add('show');
    } else {
      warnEl.classList.remove('show');
    }

    $('emptyStage').style.display = 'none';
    const rounds = summary.rounds || [];
    let startRound = 0;
    if (typeof targetRound === 'number' && targetRound >= 0 && targetRound < rounds.length) {
      startRound = targetRound;
    }
    state.roundIdx = startRound;
    state.tMs = typeof targetTMs === 'number' && targetTMs >= 0
      ? targetTMs
      : (rounds[startRound] ? rounds[startRound].resetMs : 0);
    // The URL carries both round and time. When both are present the time is
    // authoritative: a stale round parameter must not label another round's
    // clock (and the first seek snaps to the round that really contains t).
    if (typeof targetTMs === 'number' && targetTMs >= 0) {
      syncRoundIndex();
    }

    renderRoundTiles();
    renderNotes();
    ensureMovementLoaded(state.roundIdx);
    updateDrawingButtons();
    updateZoomReadout();
    resizeCanvas();
    updateURL();
    announce(`リプレイ「${$('replayTitle').textContent}」を開きました。ラウンド ${state.roundIdx + 1}。`);
  }

  async function ensureMovementLoaded(roundIdx) {
    if (!state.bundle || !state.bundle.rounds || !state.bundle.rounds[roundIdx]) return;
    const replayId = state.replayItem && state.replayItem.id;
    if (!replayId) return;
    const r = state.bundle.rounds[roundIdx];
    if (!r.movementFile || state.loadedMovements.has(roundIdx)) return;
    state.loadedMovements.add(roundIdx);
    try {
      const resp = await fetch(`/replays/${encodeURIComponent(replayId)}/${r.movementFile.split('/').map(encodeURIComponent).join('/')}`);
      if (!resp.ok) {
        // A failed fetch must not look loaded: the round would stay empty for
        // the rest of the session with no retry.
        state.loadedMovements.delete(roundIdx);
        return;
      }
      const buf = new Uint8Array(await resp.arrayBuffer());
      // The replay can be switched while the bytes are in flight; applying them
      // then would draw this replay's movement on the other replay's round.
      if (!state.replayItem || state.replayItem.id !== replayId) return;
      window.VLReplayWASM.setMovementBytes(roundIdx, buf);
    } catch {
      state.loadedMovements.delete(roundIdx);
    }
  }

  // saveChain serialises the session saves. The drawing handlers fire them
  // without awaiting, so two PUTs could be in flight at once and land out of
  // order, leaving an older snapshot (fewer strokes) as the stored state.
  let saveChain = Promise.resolve();

  async function saveSession() {
    if (!state.sessionLoadedOK || !state.replayItem) return;
    const previous = saveChain;
    let release;
    saveChain = new Promise((resolve) => { release = resolve; });
    await previous;
    try {
      await saveSessionNow();
    } finally {
      release();
    }
  }

  async function saveSessionNow() {
    if (!state.sessionLoadedOK || !state.replayItem) return;
    const drawings = {};
    for (const [round, strokes] of Object.entries(state.drawingsByRound)) {
      const annotations = (strokes || [])
        .filter((s) => Boolean(s))
        .map((s) => {
          const out = { id: s.id || `w-${round}-${Math.random().toString(36).slice(2, 9)}`, kind: s.kind || 'pen', color: s.color || '#facc15', points: s.points || [] };
          if (s.v) out.v = s.v;
          if (s.width) out.width = s.width;
          if (s.style) out.style = Object.assign({}, s.style);
          if (s.label) out.label = s.label;
          if (s.presetId) out.presetId = s.presetId;
          return out;
        });
      const ruler = state.rulersByRound[round] || null;
      if (annotations.length > 0 || ruler) {
        drawings[round] = ruler ? { annotations, ruler } : { annotations };
      }
    }
    const annotations = state.notes.map((n) => ({
      id: n.id || `n-${Date.now()}-${Math.random().toString(36).slice(2, 7)}`,
      roundNum: (Number(n.round) || 0) + 1,
      timeMs: Math.round(Number(n.tMs) || 0),
      text: n.text || '',
      tags: n.tags || [],
    }));
    try {
      const resp = await fetch(`/api/sessions/${encodeURIComponent(state.replayItem.id)}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(Object.assign({}, state.session || {}, {
          drawings,
          annotations,
          customNames: state.customNames,
        })),
      });
      if (!resp.ok) showToast('セッション保存に失敗しました');
    } catch {
      showToast('セッション保存に失敗しました');
    }
  }

  function updateURL(push = false) {
    if (!state.replayItem) return;
    const u = new URL(window.location.href);
    u.searchParams.set('replay', state.replayItem.id);
    u.searchParams.set('round', String(state.roundIdx + 1));
    u.searchParams.set('t', String(Math.round(state.tMs)));
    const next = u.toString();
    if (push && next !== window.location.href) {
      window.history.pushState(null, '', next);
    } else {
      window.history.replaceState(null, '', next);
    }
  }

  function currentRound() {
    if (!state.bundle || !state.bundle.rounds || state.bundle.rounds.length === 0) return null;
    return state.bundle.rounds[state.roundIdx] || state.bundle.rounds[0];
  }

  function syncRoundIndex() {
    if (!state.bundle || !state.bundle.rounds) return;
    const rounds = state.bundle.rounds;
    let idx = 0;
    for (let i = 0; i < rounds.length; i++) {
      if (rounds[i].resetMs <= state.tMs) idx = i;
    }
    if (idx !== state.roundIdx) {
      state.roundIdx = idx;
      clearSelection();
      state.eraseHover = null;
      state.draftStroke = null;
      renderRoundTiles();
      ensureMovementLoaded(idx);
      adoptRoundUI();
      announce(`ラウンド ${idx + 1} に移動しました。`);
    }
  }

  // selectRound is the single round switch for tiles, 前R/次R and the round
  // strip's keyboard arrows: seek to the round's start, refresh its controls,
  // and keep the strip's roving tab stop on the open round.
  function selectRound(idx, { push = true } = {}) {
    if (!state.bundle || !state.bundle.rounds || state.bundle.rounds.length === 0) return;
    const max = state.bundle.rounds.length - 1;
    const next = Math.max(0, Math.min(max, idx));
    const stripHadFocus = $('roundTiles').contains(document.activeElement);
    state.roundIdx = next;
    state.tMs = state.bundle.rounds[next].resetMs;
    state.draftStroke = null;
    state.move = null;
    clearSelection();
    state.eraseHover = null;
    renderRoundTiles();
    ensureMovementLoaded(next);
    adoptRoundUI();
    updateURL(push);
    if (stripHadFocus) {
      const tiles = $('roundTiles').querySelectorAll('.pg-rtile');
      if (tiles[next]) tiles[next].focus();
    }
    announce(`ラウンド ${next + 1}、${roundOutcome(state.bundle.rounds[next]).winLabel}。`);
  }

  // roundOutcome mirrors the native roundOutcomeOf: the winning side plus the
  // result reason. The tile paints the side as a shape so colour is not the
  // only cue (W-07/W-09).
  function roundOutcome(r) {
    const side = (r && r.winningSide) || '';
    const winLabel = side === 'defender' ? '守備勝利' : side === 'attacker' ? '攻め勝利' : '未決';
    let reason = '';
    const result = (r && r.result) || '';
    if (result === 'defuse' || (r && r.defuseMs != null)) reason = 'スパイク解除';
    else if (result === 'detonate' || (r && r.explodeMs != null)) reason = 'スパイク爆破';
    else if (result === 'time_expired') reason = '時間切れ防衛';
    else if (side) reason = '殲滅決着';
    return {
      side: side === 'defender' ? 'def' : side === 'attacker' ? 'atk' : 'none',
      winLabel,
      reason,
      label: reason ? `${winLabel}（${reason}）` : winLabel,
    };
  }

  function renderRoundTiles() {
    const wrap = $('roundTiles');
    wrap.innerHTML = '';
    if (!state.bundle || !state.bundle.rounds) return;
    state.bundle.rounds.forEach((r, i) => {
      const outcome = roundOutcome(r);
      const btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'pg-rtile';
      if (outcome.side === 'def') btn.classList.add('win-def');
      if (outcome.side === 'atk') btn.classList.add('win-atk');
      if (i === state.roundIdx) btn.classList.add('current');
      btn.tabIndex = i === state.roundIdx ? 0 : -1;
      if (i === state.roundIdx) btn.setAttribute('aria-current', 'true');
      btn.setAttribute('aria-label', `ラウンド ${(r.roundNumber || i) + 1} ${outcome.label}`);
      btn.title = `ラウンド ${(r.roundNumber || i) + 1} ${outcome.label}`;
      btn.innerHTML = `<span class="pg-outcome ${outcome.side}" aria-hidden="true"></span><span>${(r.roundNumber || i) + 1}</span>`;
      btn.onclick = () => selectRound(i);
      wrap.appendChild(btn);
    });
  }

  // The round strip is one roving tab stop (W-07): arrows change the open
  // round, Home/End jump to the ends, and focus follows the selection.
  $('roundTiles').addEventListener('keydown', (event) => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
    if (!event.target.classList || !event.target.classList.contains('pg-rtile')) return;
    event.preventDefault();
    event.stopPropagation();
    let next = state.roundIdx;
    if (event.key === 'ArrowLeft') next -= 1;
    else if (event.key === 'ArrowRight') next += 1;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = (state.bundle && state.bundle.rounds ? state.bundle.rounds.length - 1 : 0);
    selectRound(next);
    const tiles = $('roundTiles').querySelectorAll('.pg-rtile');
    if (tiles[next]) tiles[next].focus();
  });

  // ---- screen <-> world helpers (selection, eraser, overlay) -------------

  function viewportOpts() {
    return JSON.stringify({
      rotationDeg: state.rotationDeg,
      zoom: state.zoom,
      panX: state.panX,
      panY: state.panY,
    });
  }

  function screenToWorldPoint(sx, sy, rect) {
    const p = window.VLReplayWASM.screenToWorld(sx, sy, rect.width, rect.height, viewportOpts());
    return { x: p.x, y: p.y };
  }

  // viewportTransform derives the affine world->screen mapping from three
  // screenToWorld samples, because the WASM API exposes only the forward
  // mapping. The renderer's viewport is affine in (sx, sy) with rotation, zoom
  // and pan, so the inverse is exact.
  function viewportTransform(rect) {
    const opts = viewportOpts();
    const p0 = window.VLReplayWASM.screenToWorld(0, 0, rect.width, rect.height, opts);
    const px = window.VLReplayWASM.screenToWorld(1, 0, rect.width, rect.height, opts);
    const py = window.VLReplayWASM.screenToWorld(0, 1, rect.width, rect.height, opts);
    const ax = px.x - p0.x;
    const ay = px.y - p0.y;
    const bx = py.x - p0.x;
    const by = py.y - p0.y;
    const det = ax * by - ay * bx;
    return {
      toScreen(wx, wy) {
        if (Math.abs(det) < 1e-12) return { x: 0, y: 0 };
        const dx = wx - p0.x;
        const dy = wy - p0.y;
        return {
          x: (by * dx - bx * dy) / det,
          y: (ax * dy - ay * dx) / det,
        };
      },
      // world centimetres per CSS pixel, from the same samples.
      worldPerPixel: Math.max(Math.hypot(ax, ay), Math.hypot(bx, by)),
    };
  }

  function distToSegment(px, py, ax, ay, bx, by) {
    const vx = bx - ax;
    const vy = by - ay;
    const lengthSq = vx * vx + vy * vy;
    if (lengthSq <= 1e-6) return Math.hypot(px - ax, py - ay);
    let t = ((px - ax) * vx + (py - ay) * vy) / lengthSq;
    t = Math.max(0, Math.min(1, t));
    return Math.hypot(px - (ax + t * vx), py - (ay + t * vy));
  }

  // hitTestDrawings finds the drawing under a canvas point in screen space, as
  // the native hitTestDrawings does: the most recent annotation wins, an arrow
  // also hits near its tip, and the ruler is tested after every annotation.
  function hitTestDrawings(sx, sy, rect) {
    if (!state.bundle) return null;
    const strokes = state.drawingsByRound[roundKey()] || [];
    const ruler = state.rulersByRound[roundKey()] || null;
    if (window.VLReplayWASM && typeof window.VLReplayWASM.hitTestDrawings === 'function') {
      try {
        const opts = JSON.stringify({ rotationDeg: state.rotationDeg, zoom: state.zoom, panX: state.panX, panY: state.panY });
        const raw = window.VLReplayWASM.hitTestDrawings(sx, sy, rect.width, rect.height, opts, JSON.stringify(strokes), JSON.stringify(ruler));
        return raw ? JSON.parse(raw) : null;
      } catch {}
    }
    const t = viewportTransform(rect);
    for (let i = strokes.length - 1; i >= 0; i--) {
      const stroke = strokes[i];
      if (!stroke || !Array.isArray(stroke.points) || stroke.points.length < 2) continue;
      const pts = stroke.points.map((pt) => t.toScreen(pt[0], pt[1]));
      if (stroke.kind === 'arrow') {
        const a = pts[0];
        const b = pts[pts.length - 1];
        if (distToSegment(sx, sy, a.x, a.y, b.x, b.y) <= DRAW_TOLERANCE_PX ||
            Math.hypot(sx - b.x, sy - b.y) <= DRAW_TOLERANCE_PX + 8) {
          return { kind: 'stroke', index: i };
        }
        continue;
      }
      for (let j = 0; j < pts.length - 1; j++) {
        if (distToSegment(sx, sy, pts[j].x, pts[j].y, pts[j + 1].x, pts[j + 1].y) <= DRAW_TOLERANCE_PX) {
          return { kind: 'stroke', index: i };
        }
      }
    }
    if (ruler && ruler.start && ruler.end) {
      const a = t.toScreen(ruler.start[0], ruler.start[1]);
      const b = t.toScreen(ruler.end[0], ruler.end[1]);
      if (distToSegment(sx, sy, a.x, a.y, b.x, b.y) <= DRAW_TOLERANCE_PX) return { kind: 'ruler' };
    }
    return null;
  }

  function selectionPoints(hit) {
    if (!hit) return null;
    if (hit.kind === 'ruler') {
      const ruler = state.rulersByRound[roundKey()];
      return ruler && ruler.start && ruler.end ? [ruler.start, ruler.end] : null;
    }
    const stroke = (state.drawingsByRound[roundKey()] || [])[hit.index];
    return stroke && Array.isArray(stroke.points) ? stroke.points : null;
  }

  // drawSelectionOverlay paints the pan tool's cyan selection halo and the
  // eraser's red hover halo on top of the WASM-rendered frame. The renderer has
  // no selection API, so the overlay is drawn here from the same world points
  // the strokes are stored in.
  function drawSelectionOverlay() {
    const hover = state.eraseHover;
    const selected = state.selectedDrawing;
    const target = hover || selected;
    if (!target || !state.bundle || !window.VLReplayWASM) return;
    const rect = canvas.getBoundingClientRect();
    if (rect.width < 2 || rect.height < 2) return;
    const worldPoints = selectionPoints(target);
    if (!worldPoints || worldPoints.length < 2) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    const t = viewportTransform(rect);
    const pts = worldPoints.map((pt) => t.toScreen(pt[0], pt[1]));
    const dpr = window.devicePixelRatio || 1;
    ctx.save();
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.lineJoin = 'round';
    ctx.lineCap = 'round';
    ctx.beginPath();
    ctx.moveTo(pts[0].x, pts[0].y);
    for (let i = 1; i < pts.length; i++) ctx.lineTo(pts[i].x, pts[i].y);
    ctx.strokeStyle = hover ? 'rgba(239, 68, 68, 0.85)' : 'rgba(56, 189, 248, 0.68)';
    ctx.lineWidth = hover ? 9 : 8;
    ctx.stroke();
    if (!hover) {
      ctx.fillStyle = '#38bdf8';
      for (const endpoint of [pts[0], pts[pts.length - 1]]) {
        ctx.beginPath();
        ctx.arc(endpoint.x, endpoint.y, 4.2, 0, Math.PI * 2);
        ctx.fill();
      }
    }
    ctx.restore();
  }

  // ---- player HUD --------------------------------------------------------

  function playerCardLabel(pl, name) {
    const team = pl.team === 'attacker' ? '攻撃' : '防衛';
    const stateText = pl.alive ? '生存' : '脱落';
    const hp = pl.shield ? `${pl.hp}+${pl.shield}` : String(pl.hp);
    return `${name}、${team}、HP ${hp}、武器 ${pl.weapon || 'なし'}、${stateText}`;
  }

  function playerCard(pl) {
    const slot = pl.player.slot;
    let card = state.cardEls.get(slot);
    if (!card) {
      card = document.createElement('button');
      card.type = 'button';
      card.id = `pcard-${slot}`;
      card.className = 'pg-pcard';
      card.onclick = () => togglePlayerFocus(slot);
      state.cardEls.set(slot, card);
    }
    return card;
  }

  function renderCards(fs) {
    for (const pl of (fs.players || [])) {
      const slot = pl.player.slot;
      const card = playerCard(pl);
      const name = state.customNames[pl.player.subject] || pl.player.agentName || `P${slot + 1}`;
      const imgObj = state.agentImgs[(pl.player.agentUuid || '').toLowerCase()];
      const imgSrc = imgObj ? imgObj.src : '';
      const team = pl.team === 'attacker' ? 'atk' : 'def';
      const teamLabel = team === 'atk' ? 'ATK' : 'DEF';
      const hpText = pl.alive ? `${pl.hp}${pl.shield ? '+' + pl.shield : ''}` : 'DEAD';
      card.className = `pg-pcard ${team}${pl.alive ? '' : ' dead'}${state.focusedSlot === slot ? ' focused' : ''}`;
      card.setAttribute('aria-pressed', state.focusedSlot === slot ? 'true' : 'false');
      const label = playerCardLabel(pl, name);
      if (card.getAttribute('aria-label') !== label) card.setAttribute('aria-label', label);
      if (card.title !== name) card.title = name;
      card.innerHTML = `
        ${imgSrc ? `<img src="${esc(imgSrc)}" alt="" />` : ''}
        <span class="pg-pinfo">
          <span class="pg-prow">
            <span class="pg-pname">${esc(name)}</span>
          </span>
          <span class="pg-pmeta">
            <span class="pg-pmeta-left">
              <span class="pg-side ${team}">${teamLabel}</span>
              <span class="pg-pweapon">${esc(pl.weapon || '')}</span>
            </span>
            <span class="pg-php">${esc(hpText)}</span>
          </span>
          <span class="pg-hpbar"><span class="pg-hpfill${pl.hp <= 25 ? ' low' : ''}" style="width:${Math.min(100, pl.hp)}%"></span></span>
        </span>`;
      const row = pl.team === 'attacker' ? $('teamAtkRow') : $('teamDefRow');
      if (card.parentElement !== row) row.appendChild(card);
    }
  }

  function togglePlayerFocus(slot) {
    state.focusedSlot = state.focusedSlot === slot ? -1 : slot;
    if (state.lastFrameState) {
      renderHudAndTimeline(state.lastFrameState);
      renderInspector(state.lastFrameState);
    }
    resizeCanvas();
    if (state.focusedSlot >= 0 && state.lastFrameState) {
      const pl = (state.lastFrameState.players || []).find((p) => p.player.slot === state.focusedSlot);
      if (pl) {
        const name = state.customNames[pl.player.subject] || pl.player.agentName || `P${pl.player.slot + 1}`;
        announce(`${playerCardLabel(pl, name)}。プレイヤー詳細を開きました。`);
      }
    } else {
      announce('プレイヤー詳細を閉じました。');
    }
  }

  // killSide derives the killer's side at the kill's own time, so the scrub
  // marker can encode the side as a shape rather than colour alone. The result
  // is cached per kill.
  function killSide(k) {
    if (k.killerSlot === null || k.killerSlot === undefined) return 'unknown';
    const key = `${k.round}:${k.t}`;
    if (state.killSides[key]) return state.killSides[key];
    try {
      const fs = JSON.parse(window.VLReplayWASM.frameStateAt(k.t));
      const pl = (fs.players || []).find((p) => p.player.slot === k.killerSlot);
      const side = pl ? (pl.team === 'attacker' ? 'atk' : 'def') : 'unknown';
      state.killSides[key] = side;
      return side;
    } catch {
      return 'unknown';
    }
  }

  function renderHudAndTimeline(fs) {
    state.lastFrameState = fs;
    $('scoreDef').textContent = String(fs.scoreDefender || 0);
    $('scoreAtk').textContent = String(fs.scoreAttacker || 0);
    $('scoreBox').setAttribute('aria-label', `スコア: 防衛 ${fs.scoreDefender || 0}、攻撃 ${fs.scoreAttacker || 0}`);
    $('clockText').textContent = fs.clockText || '0:00';
    $('phaseText').textContent = `R${state.roundIdx + 1} · ${String(fs.roundPhase || 'live').toUpperCase()}`;
    $('timeReadout').textContent = `${fmtTime(state.tMs)} / ${fmtTime(state.bundle.durationMs || 0)}`;

    renderCards(fs);

    // Current-round phase-band scrub bar
    const r = currentRound();
    if (r) {
      const span = Math.max(1, r.endMs - r.resetMs);
      const pct = (ms) => `${Math.max(0, Math.min(100, ((ms - r.resetMs) / span) * 100))}%`;
      $('scrubBuy').style.width = r.buyEndMs > r.resetMs ? pct(r.buyEndMs) : '0%';
      if (r.plantMs) {
        $('scrubPlanted').style.left = pct(r.plantMs);
        const pEnd = r.defuseMs || r.explodeMs || r.endMs;
        $('scrubPlanted').style.width = `${Math.max(0, Math.min(100, ((pEnd - r.plantMs) / span) * 100))}%`;
      } else {
        $('scrubPlanted').style.width = '0%';
      }
      const playedPct = pct(state.tMs);
      $('scrubPlayed').style.width = playedPct;
      $('scrubHead').style.left = playedPct;

      const markers = $('scrubMarkers');
      markers.innerHTML = '';
      for (const k of (state.bundle.kills || [])) {
        if (k.round !== state.roundIdx) continue;
        const m = document.createElement('div');
        const side = killSide(k);
        m.className = `pg-marker ${side}${k.headshot ? ' headshot' : ''}`;
        m.style.left = pct(k.t);
        const sideLabel = side === 'def' ? '防衛' : side === 'atk' ? '攻撃' : '不明';
        m.title = `${sideLabel}のキル${k.headshot ? '（ヘッドショット）' : ''} ${fmtTime(k.t - r.resetMs)}`;
        m.setAttribute('aria-hidden', 'true');
        markers.appendChild(m);
      }
    }
    // Keep the focused player's inspector live while the clock advances.
    renderInspector(fs);
    updateScrubA11y();
    updateCanvasSummary(fs);
  }

  // updateCanvasSummary keeps the canvas's accessible name describing the map
  // state (W-11): round, clock, score and alive counts, not just "canvas".
  function updateCanvasSummary(fs) {
    const players = fs.players || [];
    const defAlive = players.filter((p) => p.alive && p.team !== 'attacker').length;
    const atkAlive = players.filter((p) => p.alive && p.team === 'attacker').length;
    const total = players.length || 10;
    canvas.setAttribute('aria-label',
      `ミニマップ、ラウンド ${state.roundIdx + 1}、${fmtTime(state.tMs)}、` +
      `DEF ${fs.scoreDefender || 0} - ${fs.scoreAttacker || 0} ATK、` +
      `生存 ${defAlive + atkAlive} / ${total}、防衛 ${defAlive}、攻撃 ${atkAlive}。`);
  }

  // updateScrubA11y keeps the scrub bar's ARIA values in step with the clock so
  // assistive technology hears the playhead position, not just a filled div.
  function updateScrubA11y() {
    const el = $('scrubBar');
    if (!el) return;
    const r = currentRound();
    if (!r) {
      el.setAttribute('aria-valuenow', '0');
      el.setAttribute('aria-valuetext', '再生位置なし');
      return;
    }
    const span = Math.max(1, r.endMs - r.resetMs);
    const pct = Math.max(0, Math.min(100, ((state.tMs - r.resetMs) / span) * 100));
    el.setAttribute('aria-valuenow', String(Math.round(pct)));
    el.setAttribute('aria-valuetext', `ラウンド ${state.roundIdx + 1} ${fmtTime(state.tMs - r.resetMs)} / ${fmtTime(span)}`);
  }

  function renderInspector(fs) {
    const el = $('inspector');
    if (state.focusedSlot < 0 || !fs || !fs.players) {
      el.classList.add('collapsed');
      return;
    }
    const pl = fs.players.find((p) => p.player.slot === state.focusedSlot);
    if (!pl) {
      el.classList.add('collapsed');
      return;
    }
    el.classList.remove('collapsed');
    const name = state.customNames[pl.player.subject] || pl.player.agentName;
    $('inspectorBody').innerHTML = `
      <div class="pg-inspector-name">${esc(name)} (${esc(pl.player.agentName)})</div>
      <div>チーム: <strong>${pl.team === 'attacker' ? 'ATK' : 'DEF'}</strong></div>
      <div>HP: <strong>${pl.hp}</strong> / シールド: <strong>${pl.shield}</strong></div>
      <div>武器: <strong>${esc(pl.weapon || '-')}</strong></div>
      <div>所持金: <strong>$${pl.money}</strong> / ウルト: <strong>${pl.ultPoints}</strong></div>
      <div>K / D / A: <strong>${pl.kills} / ${pl.deaths} / ${pl.assists}</strong></div>
    `;
  }

  function renderNotes() {
    const list = $('notesList');
    list.innerHTML = '';
    if (state.notes.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'pg-notes-empty';
      empty.textContent = 'メモはまだありません';
      list.appendChild(empty);
      return;
    }
    state.notes.forEach((n, index) => {
      const item = document.createElement('div');
      item.className = 'pg-note-item';
      const row = document.createElement('button');
      row.type = 'button';
      row.className = 'pg-replay-row pg-note-row';
      row.dataset.noteIndex = String(index);
      row.setAttribute('aria-label', `メモ ${fmtTime(n.tMs || 0)} ${n.text || ''}`);
      row.innerHTML = `<span><strong class="pg-note-time">${fmtTime(n.tMs || 0)}</strong> ${esc(n.text || '')}</span>`;
      row.onclick = () => {
        state.tMs = n.tMs || 0;
        syncRoundIndex();
        updateURL();
        announce(`メモの時刻 ${fmtTime(n.tMs || 0)} に移動しました。`);
      };
      // W-13: notes are a real list, not an append-only log. The delete button
      // is a sibling of the jump button (no nested buttons) and keeps the
      // keyboard focus after the row disappears.
      const del = document.createElement('button');
      del.type = 'button';
      del.className = 'pg-note-delete';
      del.dataset.noteIndex = String(index);
      del.setAttribute('aria-label', `メモ ${fmtTime(n.tMs || 0)} を削除`);
      del.title = 'メモを削除';
      del.innerHTML = '<svg viewBox="0 0 24 24" aria-hidden="true" focusable="false"><g fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h16"/><path d="M10 7V4h4v3"/><path d="M6 7l1 13h10l1-13"/><path d="M10 11v5m4-5v5"/></g></svg>';
      del.onclick = () => {
        state.notes.splice(index, 1);
        renderNotes();
        saveSession();
        announce('メモを削除しました。');
        const rows = $('notesList').querySelectorAll('.pg-note-row');
        if (rows.length > 0) {
          rows[Math.min(index, state.notes.length - 1)].focus();
        } else {
          $('noteInput').focus();
        }
      };
      item.append(row, del);
      list.appendChild(item);
    });
  }

  // ---- round drawing history (undo / redo / 全消去) -----------------------

  function roundKey(roundIdx = state.roundIdx) {
    return String(roundIdx);
  }

  function cloneDrawings(strokes) {
    return (strokes || []).map((stroke) => ({
      ...stroke,
      points: (stroke.points || []).map((pt) => [pt[0], pt[1]]),
    }));
  }

  function cloneRuler(ruler) {
    if (!ruler || !ruler.start || !ruler.end) return null;
    return { start: [ruler.start[0], ruler.start[1]], end: [ruler.end[0], ruler.end[1]] };
  }

  function snapshotDrawings(roundIdx = state.roundIdx) {
    const key = roundKey(roundIdx);
    return {
      drawings: cloneDrawings(state.drawingsByRound[key]),
      ruler: cloneRuler(state.rulersByRound[key]),
    };
  }

  function restoreDrawingSnapshot(snapshot) {
    const key = roundKey();
    state.drawingsByRound[key] = cloneDrawings(snapshot.drawings);
    if (snapshot.ruler) state.rulersByRound[key] = cloneRuler(snapshot.ruler);
    else delete state.rulersByRound[key];
    state.draftStroke = null;
  }

  // pushDrawingHistory records the pre-mutation state as the step an undo
  // returns to and drops the redo branch, like the native pushUndoSnapshot.
  function pushDrawingHistorySnapshot(snapshot) {
    const key = roundKey();
    const undo = state.historyByRound[key] || (state.historyByRound[key] = []);
    undo.push(snapshot);
    if (undo.length > MAX_DRAW_HISTORY) undo.shift();
    state.redoByRound[key] = [];
    updateDrawingButtons();
  }

  function pushDrawingHistory() {
    pushDrawingHistorySnapshot(snapshotDrawings());
  }

  function hasRoundDrawings(roundIdx = state.roundIdx) {
    const key = roundKey(roundIdx);
    return (state.drawingsByRound[key] || []).length > 0 || !!state.rulersByRound[key];
  }

  function updateDrawingButtons() {
    const key = roundKey();
    const undoBtn = $('btnUndo');
    const redoBtn = $('btnRedo');
    const clearBtn = $('btnClearAll');
    const deleteBtn = $('btnDeleteSelected');
    if (undoBtn) undoBtn.disabled = (state.historyByRound[key] || []).length === 0;
    if (redoBtn) redoBtn.disabled = (state.redoByRound[key] || []).length === 0;
    if (clearBtn) clearBtn.disabled = !hasRoundDrawings();
    if (deleteBtn) deleteBtn.disabled = !state.selectedDrawing;
  }

  function afterDrawingChange() {
    updateDrawingButtons();
    saveSession();
  }

  // adoptRoundUI refreshes the round-scoped controls after a round switch: the
  // per-round history is independent, so undo/redo and 全消去 re-read it.
  function adoptRoundUI() {
    state.draftStroke = null;
    updateDrawingButtons();
  }

  function undoDrawing() {
    const key = roundKey();
    const undo = state.historyByRound[key] || [];
    if (undo.length === 0) return false;
    state.move = null;
    clearSelection();
    const current = snapshotDrawings();
    const previous = undo.pop();
    const redo = state.redoByRound[key] || (state.redoByRound[key] = []);
    redo.push(current);
    if (redo.length > MAX_DRAW_HISTORY) redo.shift();
    restoreDrawingSnapshot(previous);
    afterDrawingChange();
    announce('元に戻しました。');
    return true;
  }

  function redoDrawing() {
    const key = roundKey();
    const redo = state.redoByRound[key] || [];
    if (redo.length === 0) return false;
    state.move = null;
    clearSelection();
    const current = snapshotDrawings();
    const next = redo.pop();
    const undo = state.historyByRound[key] || (state.historyByRound[key] = []);
    undo.push(current);
    if (undo.length > MAX_DRAW_HISTORY) undo.shift();
    restoreDrawingSnapshot(next);
    afterDrawingChange();
    announce('やり直しました。');
    return true;
  }

  // clearRoundDrawings is the 全消去 command: one undoable step that clears the
  // round's drawings AND its ruler, as the native clearDrawings does. A round
  // with nothing to clear leaves the history untouched, so the command is inert.
  function clearRoundDrawings() {
    if (!hasRoundDrawings()) return false;
    clearSelection();
    state.move = null;
    pushDrawingHistory();
    const key = roundKey();
    delete state.drawingsByRound[key];
    delete state.rulersByRound[key];
    state.draftStroke = null;
    afterDrawingChange();
    showToast('このラウンドの定規と描画を消去しました（Ctrl+Z で元に戻せます）');
    announce('このラウンドの定規と描画をすべて消去しました。');
    return true;
  }

  // ---- selection / drag / delete (W-05/W-11) -----------------------------

  function clearSelection() {
    if (state.selectedDrawing) announce('選択を解除しました。');
    state.selectedDrawing = null;
    state.eraseHover = null;
    updateDrawingButtons();
  }

  function beginSelectionMove(hit, world) {
    const already = state.selectedDrawing &&
      state.selectedDrawing.kind === hit.kind &&
      state.selectedDrawing.index === hit.index;
    state.selectedDrawing = hit;
    state.move = {
      active: true,
      hit,
      startWorld: world,
      from: snapshotDrawings(),
      changed: false,
    };
    updateDrawingButtons();
    if (!already) announce('描画を選択しました。ドラッグで移動、Delete で削除できます。');
  }

  function moveSelectionTo(world) {
    const move = state.move;
    if (!move || !move.active) return;
    const dx = world.x - move.startWorld.x;
    const dy = world.y - move.startWorld.y;
    if (Math.hypot(dx, dy) > SELECTION_MOVE_MIN_CM) move.changed = true;
    const key = roundKey();
    if (move.hit.kind === 'ruler') {
      const from = move.from.ruler;
      if (!from) return;
      state.rulersByRound[key] = {
        start: [from.start[0] + dx, from.start[1] + dy],
        end: [from.end[0] + dx, from.end[1] + dy],
      };
      return;
    }
    const strokes = cloneDrawings(move.from.drawings);
    const stroke = strokes[move.hit.index];
    if (!stroke) return;
    stroke.points = (stroke.points || []).map((pt) => [pt[0] + dx, pt[1] + dy]);
    state.drawingsByRound[key] = strokes;
  }

  // endSelectionMove finishes a pan-tool move: a drag that travelled records
  // one undo step and saves the round; a press that only selected restores the
  // pre-drag state exactly, like the native endSelectionMove.
  function endSelectionMove(canceled = false) {
    const move = state.move;
    if (!move || !move.active) {
      state.move = null;
      return;
    }
    move.active = false;
    if (canceled || !move.changed) {
      restoreDrawingSnapshot(move.from);
    } else {
      pushDrawingHistorySnapshot(move.from);
      afterDrawingChange();
      announce('描画を移動しました。');
    }
    state.move = null;
    updateDrawingButtons();
  }

  function deleteSelectedDrawing() {
    const hit = state.selectedDrawing;
    if (!hit) return false;
    pushDrawingHistory();
    const key = roundKey();
    if (hit.kind === 'ruler') {
      delete state.rulersByRound[key];
    } else {
      const strokes = state.drawingsByRound[key] || [];
      strokes.splice(hit.index, 1);
      if (strokes.length === 0) delete state.drawingsByRound[key];
    }
    state.selectedDrawing = null;
    state.move = null;
    afterDrawingChange();
    announce('選択中の描画を削除しました。');
    return true;
  }

  // eraseAt removes whatever drawing is under the pointer. The first erase of
  // a drag records one undo step, so an eraser drag is one undoable edit (as
  // the native erasePushed does); every erase is persisted.
  function eraseAt(sx, sy, rect, push) {
    const hit = hitTestDrawings(sx, sy, rect);
    if (!hit) return false;
    if (push && !state.erasePushed) {
      pushDrawingHistory();
      state.erasePushed = true;
    }
    const key = roundKey();
    if (hit.kind === 'ruler') {
      delete state.rulersByRound[key];
    } else {
      const strokes = state.drawingsByRound[key] || [];
      strokes.splice(hit.index, 1);
      if (strokes.length === 0) delete state.drawingsByRound[key];
    }
    if (state.selectedDrawing === hit) state.selectedDrawing = null;
    afterDrawingChange();
    announce('描画を消去しました。');
    return true;
  }

  function updateZoomReadout() {
    const el = $('zoomReadout');
    if (!el) return;
    const label = `${state.zoom.toFixed(1)}x`;
    el.textContent = label;
    el.setAttribute('aria-label', `拡大率 ${label}`);
  }

  // ---- replay library dialog (W-04, W-22) --------------------------------
  //
  // Rows stay real buttons (the direct-manipulation fix from the previous
  // pass); each row's management actions are sibling buttons beside it, so no
  // button is nested in another. The management surface mirrors the native
  // ライブラリ picker (internal/nativeui/picker.go): source filter chips with
  // counts, a result count, inline rename (Enter/blur saves, Escape cancels),
  // and a two-step delete whose second step is danger-styled.

  let pickerReturnFocus = null;
  let jobPollTimer = 0;
  const PICKER_FILTERS = ['', 'vlrr', 'v2t', 'imported'];

  function pickerItem(id) {
    return state.replays.find((r) => r.id === id) || null;
  }

  function pickerTitle(item) {
    return item.customTitle || item.title || item.id;
  }

  function pickerSourceCounts() {
    const counts = { '': state.replays.length, vlrr: 0, v2t: 0, imported: 0 };
    for (const r of state.replays) {
      const source = r.source || 'vlrr';
      counts[source] = (counts[source] || 0) + 1;
    }
    return counts;
  }

  function visiblePickerItems() {
    const q = ($('pickerSearch').value || '').trim().toLowerCase();
    return state.replays.filter((r) => {
      if (state.pickerFilter && (r.source || 'vlrr') !== state.pickerFilter) return false;
      if (!q) return true;
      return `${r.title || ''} ${r.customTitle || ''} ${r.mapName || ''} ${r.id || ''}`.toLowerCase().includes(q);
    });
  }

  function openPicker(trigger) {
    pickerReturnFocus = trigger || document.activeElement;
    $('pickerModal').classList.add('open');
    refreshReplays();
    refreshIngestJobs({ quiet: true });
    renderIngestJobs();
    $('pickerSearch').focus();
  }

  function closePicker({ restoreFocus = true } = {}) {
    $('pickerModal').classList.remove('open');
    stopJobPolling();
    state.pickerRenaming = '';
    state.pickerConfirmDelete = '';
    state.pickerFocus = null;
    if (restoreFocus && pickerReturnFocus && typeof pickerReturnFocus.focus === 'function') {
      pickerReturnFocus.focus();
    }
    pickerReturnFocus = null;
  }

  // trapPickerFocus keeps Tab and Shift+Tab inside the dialog: an aria-modal
  // dialog never lets focus wander into the page behind it.
  function trapPickerFocus(event) {
    if (event.key !== 'Tab') return;
    const modal = $('pickerModal');
    const focusables = Array.from(modal.querySelectorAll(
      'button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), a[href], [tabindex]:not([tabindex="-1"])'
    )).filter((el) => el.getClientRects().length > 0);
    if (focusables.length === 0) {
      event.preventDefault();
      modal.querySelector('.pg-modal').focus();
      return;
    }
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    const active = document.activeElement;
    if (event.shiftKey) {
      if (active === first || !modal.contains(active)) {
        event.preventDefault();
        last.focus();
      }
    } else if (active === last || !modal.contains(active)) {
      event.preventDefault();
      first.focus();
    }
  }

  function renderPickerFilters() {
    const counts = pickerSourceCounts();
    document.querySelectorAll('.pg-chip[data-source]').forEach((chip) => {
      const source = chip.dataset.source || '';
      const active = source === state.pickerFilter;
      chip.classList.toggle('active', active);
      chip.setAttribute('aria-pressed', active ? 'true' : 'false');
      const label = chip.querySelector('.pg-chip-count');
      if (label) label.textContent = String(counts[source] || 0);
    });
  }

  function setPickerFilter(source) {
    if (!PICKER_FILTERS.includes(source)) return;
    state.pickerFilter = source;
    state.pickerRenaming = '';
    state.pickerConfirmDelete = '';
    state.pickerFocus = null; // the activated chip keeps focus
    renderPickerList();
    announce(`${source === '' ? 'すべて' : sourceBadgeLabel(source)}のリプレイを表示しました。`);
  }

  // focusPickerTarget restores keyboard focus after a re-render. It runs at the
  // end of renderPickerList, so rename/delete/filter never drop focus to BODY.
  function focusPickerTarget() {
    const target = state.pickerFocus;
    if (!target) return;
    state.pickerFocus = null;
    const el = $('pickerList').querySelector(
      `[data-replay-id="${target.id}"][data-action="${target.action}"]`
    );
    if (!el) {
      $('pickerSearch').focus();
      return;
    }
    el.focus();
    if (target.action === 'rename-input' && typeof el.select === 'function') el.select();
  }

  function pickerRowAction(label, action, id, extraClass) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = `pg-rowbtn${extraClass ? ' ' + extraClass : ''}`;
    btn.dataset.replayId = id;
    btn.dataset.action = action;
    btn.textContent = label;
    return btn;
  }

  function renderPickerRename(item) {
    const box = document.createElement('div');
    box.className = 'pg-replay-rename';
    const input = document.createElement('input');
    input.type = 'text';
    input.className = 'pg-input pg-rename-input';
    input.maxLength = 120;
    input.value = item.customTitle || '';
    input.placeholder = pickerTitle(item);
    input.dataset.replayId = item.id;
    input.dataset.action = 'rename-input';
    input.setAttribute('aria-label', `${pickerTitle(item)} の新しい名前。空にすると既定のタイトルに戻ります。`);
    let settled = false;
    const finish = (commit) => {
      if (settled) return;
      settled = true;
      if (commit) commitPickerRename(item.id, input.value);
      else cancelPickerRename(item.id);
    };
    // Enter saves, Escape cancels; the stopPropagation keeps the dialog's
    // Escape-to-close handler from firing while the editor is open.
    input.addEventListener('keydown', (event) => {
      if (event.key === 'Enter') {
        event.preventDefault();
        event.stopPropagation();
        finish(true);
      } else if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        finish(false);
      }
    });
    // Blur saves (the task's inline-rename contract), except when the blur was
    // caused by activating 取消: that button must cancel, not save.
    input.addEventListener('blur', (event) => {
      const next = event.relatedTarget;
      if (next && next.dataset && next.dataset.action === 'rename-cancel') return;
      finish(true);
    });
    const save = pickerRowAction('保存', 'rename-save', item.id);
    save.onclick = () => finish(true);
    const cancel = pickerRowAction('取消', 'rename-cancel', item.id);
    cancel.onclick = () => finish(false);
    box.append(input, save, cancel);
    return box;
  }

  function renderPickerDeleteConfirm(item) {
    const box = document.createElement('div');
    box.className = 'pg-replay-delete-confirm';
    box.setAttribute('role', 'group');
    box.setAttribute('aria-label', `${pickerTitle(item)} を削除しますか`);
    const text = document.createElement('span');
    text.className = 'pg-replay-confirm-text';
    text.textContent = '削除しますか？';
    const yes = pickerRowAction('削除する', 'delete-confirm', item.id, 'confirm');
    yes.onclick = () => confirmPickerDelete(item.id);
    const no = pickerRowAction('取消', 'delete-cancel', item.id);
    no.onclick = () => cancelPickerDelete(item.id);
    box.append(text, yes, no);
    return box;
  }

  function renderPickerItem(item) {
    const current = !!(state.replayItem && state.replayItem.id === item.id);
    const wrap = document.createElement('div');
    wrap.className = `pg-replay-item${current ? ' current' : ''}`;
    wrap.dataset.replayId = item.id;

    if (state.pickerRenaming === item.id) {
      wrap.appendChild(renderPickerRename(item));
      return wrap;
    }

    const row = document.createElement('button');
    row.type = 'button';
    row.className = 'pg-replay-row';
    row.dataset.replayId = item.id;
    row.dataset.action = 'open';
    row.setAttribute('aria-label',
      `${pickerTitle(item)}、${item.mapName || 'マップ不明'}、${item.roundCount || 0} ラウンド、${fmtTime(item.durationMs || 0)}、${sourceBadgeLabel(item.source)}${current ? '、表示中' : ''}`);
    if (current) row.setAttribute('aria-current', 'true');
    row.innerHTML = `
      <span>
        <span class="pg-replay-title">${esc(pickerTitle(item))}</span>
        ${current ? '<span class="pg-replay-current">表示中</span>' : ''}
        <span class="pg-replay-meta">${esc(item.mapName || '')} · ${item.roundCount || 0}R · ${fmtTime(item.durationMs || 0)}</span>
      </span>
      <span class="pg-badge src-${esc(item.source || 'vlrr')}">${sourceBadgeLabel(item.source)}</span>
    `;
    row.onclick = () => {
      closePicker();
      openReplay(item.id);
    };
    wrap.appendChild(row);

    if (state.pickerConfirmDelete === item.id) {
      wrap.appendChild(renderPickerDeleteConfirm(item));
    } else {
      const actions = document.createElement('div');
      actions.className = 'pg-replay-actions';
      const rename = pickerRowAction('名前を変更', 'rename', item.id);
      rename.setAttribute('aria-label', `${pickerTitle(item)} の名前を変更`);
      rename.onclick = () => startPickerRename(item.id);
      const del = pickerRowAction('削除', 'delete', item.id, 'danger');
      del.setAttribute('aria-label', `${pickerTitle(item)} を削除`);
      del.onclick = () => startPickerDelete(item.id);
      actions.append(rename, del);
      wrap.appendChild(actions);
    }
    return wrap;
  }

  function startPickerRename(id) {
    const item = pickerItem(id);
    if (!item) return;
    state.pickerRenaming = id;
    state.pickerConfirmDelete = '';
    state.pickerFocus = { id, action: 'rename-input' };
    renderPickerList();
    announce(`「${pickerTitle(item)}」の名前を変更します。`);
  }

  function cancelPickerRename(id) {
    state.pickerRenaming = '';
    state.pickerFocus = { id, action: 'rename' };
    renderPickerList();
    announce('名前の変更をキャンセルしました。');
  }

  async function commitPickerRename(id, rawValue) {
    const item = pickerItem(id);
    if (!item) return;
    const title = String(rawValue == null ? '' : rawValue).trim();
    const previous = item.customTitle || '';
    state.pickerRenaming = '';
    state.pickerFocus = { id, action: 'rename' };
    if (title === previous) {
      renderPickerList();
      return;
    }
    item.customTitle = title;
    renderPickerList();
    try {
      const resp = await fetch(`/api/replays/${encodeURIComponent(id)}/title`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title }),
      });
      if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
      const res = await resp.json().catch(() => ({}));
      item.customTitle = res && typeof res.customTitle === 'string' ? res.customTitle : title;
      if (state.replayItem && state.replayItem.id === id) {
        state.replayItem.customTitle = item.customTitle;
        $('replayTitle').textContent = pickerTitle(state.replayItem);
        $('replayTitle').title = $('replayTitle').textContent;
      }
      showToast(item.customTitle ? 'タイトルを変更しました' : 'タイトルを既定に戻しました');
      announce(`タイトルを「${pickerTitle(item)}」に変更しました。`);
    } catch {
      item.customTitle = previous;
      showToast('タイトルの変更に失敗しました');
      announce('タイトルの変更に失敗しました。');
      state.pickerFocus = { id, action: 'rename' };
      renderPickerList();
    }
  }

  function startPickerDelete(id) {
    const item = pickerItem(id);
    if (!item) return;
    state.pickerConfirmDelete = id;
    state.pickerRenaming = '';
    state.pickerFocus = { id, action: 'delete-confirm' };
    renderPickerList();
    announce(`「${pickerTitle(item)}」を削除しますか。削除するか取消を選んでください。`);
  }

  function cancelPickerDelete(id) {
    state.pickerConfirmDelete = '';
    state.pickerFocus = { id, action: 'delete' };
    renderPickerList();
    announce('削除をキャンセルしました。');
  }

  // resetViewerAfterDelete is the edge case where the open replay is deleted
  // from the library: the stage goes back to its empty state instead of showing
  // a replay that no longer exists.
  function resetViewerAfterDelete() {
    state.replayItem = null;
    state.bundle = null;
    state.playing = false;
    state.tMs = 0;
    state.roundIdx = 0;
    state.notes = [];
    state.session = null;
    state.sessionLoadedOK = false;
    state.selectedDrawing = null;
    state.move = null;
    state.erasing = false;
    state.eraseHover = null;
    state.draftStroke = null;
    state.focusedSlot = -1;
    state.loadedMovements.clear();
    resetCards();
    $('replayTitle').textContent = 'リプレイ未選択';
    $('replayTitle').title = '';
    $('srcBadge').textContent = 'vlreplay';
    $('srcBadge').className = 'pg-badge';
    $('emptyStage').style.display = '';
    $('bootMsg').textContent = '表示していたリプレイは削除されました。ライブラリを開いて別のリプレイを選んでください。';
    $('btnEmptyLibrary').style.display = 'inline-flex';
    $('inspector').classList.add('collapsed');
    $('coachDrawer').classList.remove('open');
    renderNotes();
    updateDrawingButtons();
    const u = new URL(window.location.href);
    u.searchParams.delete('replay');
    u.searchParams.delete('round');
    u.searchParams.delete('t');
    window.history.replaceState(null, '', u.toString());
    const ctx = canvas.getContext('2d');
    if (ctx) {
      ctx.setTransform(1, 0, 0, 1, 0, 0);
      ctx.clearRect(0, 0, canvas.width, canvas.height);
    }
    resizeCanvas();
  }

  async function confirmPickerDelete(id) {
    const item = pickerItem(id);
    if (!item) return;
    const title = pickerTitle(item);
    const wasCurrent = !!(state.replayItem && state.replayItem.id === id);
    state.pickerConfirmDelete = '';
    let ok = false;
    try {
      const resp = await fetch(`/api/replays/${encodeURIComponent(id)}`, { method: 'DELETE' });
      if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
      ok = true;
      state.replays = state.replays.filter((r) => r.id !== id);
      if (wasCurrent) resetViewerAfterDelete();
      showToast(`「${title}」を削除しました`);
      announce(`リプレイ「${title}」を削除しました。`);
    } catch {
      showToast('リプレイの削除に失敗しました');
      announce('リプレイの削除に失敗しました。');
    }
    if (ok) {
      const next = visiblePickerItems()[0];
      state.pickerFocus = next ? { id: next.id, action: 'open' } : null;
      renderPickerList();
      if (!next) $('pickerSearch').focus();
      return;
    }
    state.pickerFocus = { id, action: 'delete' };
    renderPickerList();
  }

  function renderPickerList() {
    const list = $('pickerList');
    list.innerHTML = '';
    renderPickerFilters();
    const visible = visiblePickerItems();
    $('pickerCount').textContent = `${visible.length} / ${state.replays.length} 件`;
    if (visible.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'pg-picker-empty';
      const searching = state.pickerFilter !== '' || ($('pickerSearch').value || '').trim() !== '';
      empty.textContent = searching && state.replays.length > 0
        ? '一致するリプレイがありません。検索語を変えるか、フィルタを「すべて」に戻してください。'
        : 'リプレイがありません。「取り込み」から追加できます。';
      list.appendChild(empty);
      focusPickerTarget();
      return;
    }
    for (const item of visible) list.appendChild(renderPickerItem(item));
    focusPickerTarget();
  }

  // ---- VOD analysis / ingest jobs ----------------------------------------
  //
  // The form posts the same StartVODJobRequest the native 取り込み tab sends
  // (internal/ingest.StartVODJobRequest). The map is mandatory because the
  // pipeline cannot calibrate a bundle without it, so an empty choice is an
  // inline error and never a submit. A 400 from the API is translated to a
  // Japanese message here instead of being echoed raw; the server's English
  // validation strings are contract vocabulary, not UI copy.

  const VOD_DEFAULT_FPS = 2;
  const VOD_JOB_POLL_MS = 1500;
  const VOD_KIND_LABELS = { vod: 'VOD 解析', v2t: 'VLR / VOD', vrf: '.VRF' };
  const VOD_STATUS_LABELS = { queued: '待機中', running: '実行中', completed: '完了', failed: '失敗' };
  const VOD_API_ERROR_MESSAGES = [
    ['vodUrl is required', 'VOD URL を入力してください'],
    ['startSec and endSec', '開始と終了の指定を見直してください（終了は開始より後にしてください）'],
    ['fps must be between 1 and 5', 'fps は 1〜5 の数値で入力してください'],
    ['mapName is required', 'マップを選択してください（VOD 解析では必須です）'],
    ['invalid VOD job JSON', '入力内容を送信できませんでした。入力を見直してください'],
  ];

  // parseVodClock accepts the two forms the form promises: M:SS (the server's
  // H:MM:SS is a harmless superset) and plain seconds. An empty or negative
  // value is invalid, not zero: an analysis needs an explicit closed range.
  function parseVodClock(raw) {
    const s = String(raw == null ? '' : raw).trim();
    if (!s) return null;
    if (/^\d+(?:\.\d+)?$/.test(s)) {
      const sec = Number(s);
      return Number.isFinite(sec) && sec >= 0 ? sec : null;
    }
    const parts = s.split(':');
    if (parts.length < 2 || parts.length > 3 || parts.some((part) => !/^\d+$/.test(part))) return null;
    const nums = parts.map(Number);
    return parts.length === 2
      ? nums[0] * 60 + nums[1]
      : nums[0] * 3600 + nums[1] * 60 + nums[2];
  }

  function parseVodFPS(raw) {
    const s = String(raw == null ? '' : raw).trim();
    if (s === '') return VOD_DEFAULT_FPS;
    const value = Number(s);
    return Number.isFinite(value) && value >= 1 && value <= 5 ? value : null;
  }

  function showVodError(message) {
    const el = $('vodError');
    el.textContent = message;
    el.hidden = !message;
  }

  function clearVodError() {
    showVodError('');
  }

  function validateVodForm() {
    const vodUrl = $('vodUrl').value.trim();
    if (!vodUrl) return { error: 'VOD URL を入力してください' };
    const startSec = parseVodClock($('vodStart').value);
    if (startSec === null) return { error: '開始は M:SS または秒で入力してください' };
    const endSec = parseVodClock($('vodEnd').value);
    if (endSec === null) return { error: '終了は M:SS または秒で入力してください' };
    if (endSec <= startSec) return { error: '終了は開始より後を指定してください' };
    const fps = parseVodFPS($('vodFps').value);
    if (fps === null) return { error: 'fps は 1〜5 の数値で入力してください' };
    const mapName = $('vodMap').value;
    if (!mapName) return { error: 'マップを選択してください（VOD 解析では必須です）' };
    return {
      request: {
        vodUrl,
        startSec,
        endSec,
        fps,
        mapName,
        title: $('vodTitle').value.trim(),
      },
    };
  }

  function vodAPIErrorMessage(status, raw) {
    const text = String(raw || '');
    for (const [marker, message] of VOD_API_ERROR_MESSAGES) {
      if (text.includes(marker)) return message;
    }
    if (status === 400) return '入力内容を確認してください';
    return 'VOD 解析を開始できませんでした。時間をおいて再度お試しください';
  }

  function vodCancelErrorMessage(status) {
    if (status === 400) return 'ジョブ ID が不正です';
    if (status === 404) return 'ジョブが見つかりませんでした。一覧を更新してください';
    if (status === 409) return 'このジョブは VOD 解析ではないためキャンセルできません';
    return 'VOD 解析のキャンセルに失敗しました。時間をおいて再度お試しください';
  }

  function jobActive(job) {
    return job.status === 'queued' || job.status === 'running';
  }

  function jobTitle(job) {
    return job.title || job.jobId;
  }

  function jobProgressPct(job) {
    const progress = job.status === 'completed' ? 1 : Number(job.progress) || 0;
    return Math.max(0, Math.min(100, Math.round(progress * 100)));
  }

  function jobDetail(job) {
    if (job.error) return job.error;
    if (job.message) return job.message;
    if (job.status === 'completed') return 'ライブラリから開けます';
    if (job.status === 'failed') return '取り込みに失敗しました';
    if (job.status === 'running') return '処理中...';
    return '待機中...';
  }

  function renderIngestJob(job) {
    const row = document.createElement('div');
    row.className = 'pg-job';
    row.dataset.jobId = job.jobId;
    row.dataset.kind = job.kind || '';
    row.dataset.status = job.status || '';

    const head = document.createElement('div');
    head.className = 'pg-job-head';
    const badge = document.createElement('span');
    badge.className = job.kind === 'vod' ? 'pg-job-badge pg-job-vod' : 'pg-job-badge';
    badge.textContent = VOD_KIND_LABELS[job.kind] || job.kind || 'ジョブ';
    const title = document.createElement('span');
    title.className = 'pg-job-title';
    title.textContent = jobTitle(job);
    title.title = jobTitle(job);
    const status = document.createElement('span');
    status.className = `pg-job-status ${job.status || ''}`.trim();
    status.textContent = VOD_STATUS_LABELS[job.status] || job.status || '';
    const pct = document.createElement('span');
    pct.className = 'pg-job-pct';
    pct.textContent = `${jobProgressPct(job)}%`;
    head.append(badge, title, status, pct);

    // <progress> is the native accessible bar; the stage line is the job's
    // message (for example "フレームを解析しています...") from the pipeline.
    const bar = document.createElement('progress');
    bar.className = 'pg-job-bar';
    bar.max = 100;
    bar.value = jobProgressPct(job);
    bar.setAttribute('aria-label', `${jobTitle(job)} の進捗 ${jobProgressPct(job)}%`);

    const stage = document.createElement('div');
    stage.className = 'pg-job-stage';
    stage.textContent = jobDetail(job);

    row.append(head, bar, stage);

    if (job.kind === 'vod' && jobActive(job)) {
      const actions = document.createElement('div');
      actions.className = 'pg-job-actions';
      const cancel = document.createElement('button');
      cancel.type = 'button';
      cancel.className = 'pg-rowbtn danger';
      cancel.dataset.jobId = job.jobId;
      cancel.dataset.action = 'cancel';
      cancel.disabled = state.vodCancelling === job.jobId;
      cancel.textContent = state.vodCancelling === job.jobId ? 'キャンセル中...' : 'キャンセル';
      cancel.setAttribute('aria-label', `${jobTitle(job)} の VOD 解析をキャンセル`);
      cancel.onclick = () => cancelVodJob(job.jobId);
      actions.appendChild(cancel);
      row.appendChild(actions);
    }
    return row;
  }

  function renderIngestJobs() {
    const list = $('vodJobList');
    if (!list) return;
    // Polling re-renders the list while the user may be on a cancel button:
    // keep that keyboard focus on the same job's action across the rebuild.
    const active = document.activeElement;
    const focusJob = active && active.dataset ? active.dataset.jobId : '';
    const focusAction = active && active.dataset ? active.dataset.action : '';
    list.innerHTML = '';
    $('vodJobCount').textContent = `${state.ingestJobs.length} 件`;
    if (state.ingestJobs.length === 0) {
      const empty = document.createElement('div');
      empty.className = 'pg-job-empty';
      empty.textContent = 'ジョブはありません。VOD を解析するとここに表示されます。';
      list.appendChild(empty);
      return;
    }
    for (const job of state.ingestJobs) list.appendChild(renderIngestJob(job));
    if (focusJob) {
      const next = Array.from(list.querySelectorAll('[data-action]')).find((el) =>
        el.dataset.jobId === focusJob && el.dataset.action === focusAction);
      if (next) next.focus();
    }
  }

  function stopJobPolling() {
    if (!jobPollTimer) return;
    clearTimeout(jobPollTimer);
    jobPollTimer = 0;
  }

  // A chained timeout, not a fixed-rate timer: a slow GET must not stack
  // overlapping polls, and refreshIngestJobs reschedules itself only while an
  // active job remains.
  function scheduleJobPolling() {
    stopJobPolling();
    if (!$('pickerModal').classList.contains('open')) return;
    if (!state.ingestJobs.some(jobActive)) return;
    jobPollTimer = setTimeout(() => { refreshIngestJobs({ quiet: true }); }, VOD_JOB_POLL_MS);
  }

  async function refreshIngestJobs({ quiet = false } = {}) {
    try {
      const resp = await fetch('/api/ingest/jobs');
      if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
      const data = await resp.json();
      const jobs = Array.isArray(data) ? data : [];
      const previous = new Map(state.ingestJobs.map((job) => [job.jobId, job.status]));
      const completed = jobs.find((job) =>
        job.kind === 'vod' &&
        job.status === 'completed' &&
        job.replayId &&
        previous.has(job.jobId) &&
        previous.get(job.jobId) !== 'completed');
      state.ingestJobs = jobs;
      renderIngestJobs();
      if (completed) {
        await refreshReplays();
        showToast(`VOD 解析が完了しました: ${jobTitle(completed)}`);
        announce(`VOD 解析が完了しました。${jobTitle(completed)}。`);
      }
    } catch {
      if (!quiet) showToast('ジョブ一覧を取得できませんでした');
    } finally {
      scheduleJobPolling();
    }
  }

  async function submitVodAnalysis(event) {
    event.preventDefault();
    if (state.vodSubmitting) return;
    const result = validateVodForm();
    if (result.error) {
      showVodError(result.error);
      return;
    }
    clearVodError();
    state.vodSubmitting = true;
    const button = $('btnVodAnalyze');
    const label = button.textContent;
    button.disabled = true;
    button.textContent = '解析を開始中...';
    try {
      const request = result.request;
      const resp = await fetch('/api/ingest/vod/jobs', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          vodUrl: request.vodUrl,
          startSec: request.startSec,
          endSec: request.endSec,
          fps: request.fps,
          mapName: request.mapName,
          title: request.title,
        }),
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        showVodError(vodAPIErrorMessage(resp.status, data && data.error));
        return;
      }
      if (!data || !data.jobId) {
        showVodError('VOD 解析を開始できませんでした。時間をおいて再度お試しください');
        return;
      }
      state.ingestJobs = [data, ...state.ingestJobs.filter((job) => job.jobId !== data.jobId)];
      renderIngestJobs();
      scheduleJobPolling();
      showToast(`VOD 解析を開始しました: ${jobTitle(data)}`);
      announce(`VOD 解析を開始しました。${jobTitle(data)}。`);
    } catch {
      showVodError('VOD 解析を開始できませんでした。通信状態を確認してください');
    } finally {
      state.vodSubmitting = false;
      button.disabled = false;
      button.textContent = label;
    }
  }

  async function cancelVodJob(jobId) {
    if (state.vodCancelling) return;
    state.vodCancelling = jobId;
    clearVodError();
    renderIngestJobs();
    try {
      const resp = await fetch(`/api/ingest/vod/jobs/${encodeURIComponent(jobId)}/cancel`, {
        method: 'POST',
      });
      if (!resp.ok) {
        showVodError(vodCancelErrorMessage(resp.status));
        return;
      }
      showToast('VOD 解析をキャンセルしました');
      announce('VOD 解析をキャンセルしました。');
      await refreshIngestJobs();
    } catch {
      showVodError('VOD 解析のキャンセルに失敗しました。通信状態を確認してください');
    } finally {
      state.vodCancelling = '';
      renderIngestJobs();
    }
  }

  function buildRenderOpts() {
    const rKey = String(state.roundIdx);
    const drawings = (state.drawingsByRound[rKey] || []).slice();
    const ruler = state.rulersByRound[rKey];
    if (ruler && ruler.start && ruler.end) {
      drawings.push({ kind: 'ruler', color: '#7dd3fc', points: [ruler.start, ruler.end] });
    }
    return JSON.stringify({
      rotationDeg: state.rotationDeg,
      zoom: state.zoom,
      panX: state.panX,
      panY: state.panY,
      focusedSlot: state.focusedSlot,
      showNames: state.showNames,
      showVision: state.showVision,
      showTrails: true,
      showCalls: state.showCalls,
      customNames: state.customNames,
      drawings,
      draftStroke: state.draftStroke,
    });
  }

  let hudThrottle = 0;
  function tick(now) {
    if (state.playing && state.bundle) {
      const dt = state.lastRaf ? Math.min(100, now - state.lastRaf) : 0;
      state.tMs += dt * state.speed;
      if (state.tMs >= (state.bundle.durationMs || 0)) {
        state.tMs = state.bundle.durationMs || 0;
        state.playing = false;
        $('btnPlay').textContent = '▶ 再生';
      }
      syncRoundIndex();
    }
    state.lastRaf = now;

    if (state.bundle && window.VLReplayWASM) {
      window.VLReplayWASM.renderCanvas(canvas, state.tMs, buildRenderOpts(), state.mapImg, state.agentImgs);
      drawSelectionOverlay();
      if (now - hudThrottle > 80) {
        hudThrottle = now;
        const fs = JSON.parse(window.VLReplayWASM.frameStateAt(state.tMs));
        renderHudAndTimeline(fs);
      }
    }
    requestAnimationFrame(tick);
  }

  // Event bindings
  $('btnPlay').onclick = () => {
    state.playing = !state.playing;
    $('btnPlay').textContent = state.playing ? '⏸ 一時停止' : '▶ 再生';
  };
  $('btnBack5').onclick = () => { state.tMs = Math.max(0, state.tMs - 5000); syncRoundIndex(); updateURL(); };
  $('btnFwd5').onclick = () => { if (state.bundle) { state.tMs = Math.min(state.bundle.durationMs, state.tMs + 5000); syncRoundIndex(); updateURL(); } };
  $('btnPrevR').onclick = () => selectRound(state.roundIdx - 1);
  $('btnNextR').onclick = () => selectRound(state.roundIdx + 1);
  $('speedSelect').onchange = (e) => { state.speed = parseFloat(e.target.value) || 1; };
  $('chkNames').onchange = (e) => { state.showNames = e.target.checked; };
  $('chkVision').onchange = (e) => { state.showVision = e.target.checked; };
  $('chkCalls').onchange = (e) => { state.showCalls = e.target.checked; };
  $('btnRotate').onclick = () => { state.rotationDeg = (state.rotationDeg + 90) % 360; };
  $('btnResetView').onclick = () => {
    state.zoom = 1;
    state.panX = 0;
    state.panY = 0;
    state.rotationDeg = 0;
    updateZoomReadout();
  };
  $('btnShare').onclick = async () => {
    updateURL();
    try {
      await navigator.clipboard.writeText(window.location.href);
      showToast('共有 URL をコピーしました');
    } catch {
      showToast(window.location.href);
    }
  };
  $('btnLibrary').onclick = () => openPicker($('btnLibrary'));
  $('btnEmptyLibrary').onclick = () => openPicker($('btnEmptyLibrary'));
  $('btnClosePicker').onclick = () => closePicker();
  $('pickerModal').addEventListener('click', (event) => {
    if (event.target === $('pickerModal')) closePicker();
  });
  $('pickerModal').addEventListener('keydown', trapPickerFocus);
  $('pickerSearch').oninput = renderPickerList;
  $('vodForm').addEventListener('submit', submitVodAnalysis);
  for (const id of ['vodUrl', 'vodStart', 'vodEnd', 'vodFps', 'vodMap', 'vodTitle']) {
    $(id).addEventListener('input', clearVodError);
    $(id).addEventListener('change', clearVodError);
  }
  document.querySelectorAll('.pg-chip[data-source]').forEach((chip) => {
    chip.onclick = () => setPickerFilter(chip.dataset.source || '');
  });
  $('btnCoach').onclick = () => { $('coachDrawer').classList.toggle('open'); resizeCanvas(); };
  $('btnCloseCoach').onclick = () => { $('coachDrawer').classList.remove('open'); resizeCanvas(); };
  $('btnCloseInspector').onclick = () => {
    state.focusedSlot = -1;
    $('inspector').classList.add('collapsed');
    resizeCanvas();
  };

  $('btnAddNote').onclick = () => {
    const txt = $('noteInput').value.trim();
    if (!txt) return;
    state.notes.push({ tMs: Math.round(state.tMs), round: state.roundIdx, text: txt });
    $('noteInput').value = '';
    renderNotes();
    saveSession();
    announce(`メモを記録しました。${fmtTime(state.tMs)}。`);
  };
  $('noteInput').addEventListener('keydown', (event) => {
    if (event.key !== 'Enter') return;
    event.preventDefault();
    $('btnAddNote').click();
  });

  $('btnSyncAssets').onclick = async () => {
    const btn = $('btnSyncAssets');
    const label = btn.textContent;
    btn.disabled = true;
    btn.textContent = '同期中...';
    showToast('ゲームデータを更新中...');
    try {
      const resp = await fetch('/api/assets/sync', { method: 'POST' });
      if (resp.ok) {
        const res = await resp.json();
        await loadMetadata();
        showToast(res.updated ? 'ゲームデータを更新しました' : 'ゲームデータは最新です');
      } else {
        showToast('ゲームデータの更新に失敗しました');
      }
    } catch {
      showToast('ゲームデータの更新に失敗しました');
    } finally {
      btn.disabled = false;
      btn.textContent = label;
    }
  };

  const btnImportRib = $('btnImportRib');
  const ribUrlInput = $('ribUrlInput');
  if (btnImportRib && ribUrlInput) {
    btnImportRib.onclick = async () => {
      const url = (ribUrlInput.value || '').trim();
      if (!url) return;
      btnImportRib.disabled = true;
      const orig = btnImportRib.textContent;
      btnImportRib.textContent = '取得中…';
      try {
        const resp = await fetch('/api/ingest/rib', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ url }),
        });
        const data = await resp.json().catch(() => ({}));
        if (resp.ok && data.id) {
          ribUrlInput.value = '';
          await refreshReplays();
          closePicker({ restoreFocus: false });
          await openReplay(data.id);
          showToast('RIB.GG リプレイを取り込みました');
        } else {
          showToast(data.error || 'RIB.GG の取り込みに失敗しました');
        }
      } catch {
        showToast('RIB.GG の取り込みに失敗しました');
      } finally {
        btnImportRib.disabled = false;
        btnImportRib.textContent = orig;
      }
    };
  }
  $('btnImportJson').onclick = () => $('jsonFileInput').click();
  $('jsonFileInput').onchange = async (e) => {
    const file = e.target.files && e.target.files[0];
    if (!file) return;
    const text = await file.text();
    const resp = await fetch('/api/replays/import', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Filename': file.name },
      body: text,
    });
    if (resp.ok) {
      const res = await resp.json();
      await refreshReplays();
      closePicker();
      if (res.id) openReplay(res.id);
      showToast('JSON を取り込みました');
    } else {
      showToast('取り込みに失敗しました');
    }
  };

  // Tool rail (W-01): icon-first, five tools matching the native toolbar. The
  // selected tool is the pressed button (.active + aria-pressed + a left marker
  // bar), never colour alone, and the tools are one roving tab stop with
  // Up/Down/Home/End, as a toolbar is expected to be.
  const TOOL_ORDER = ['pan', 'ruler', 'pen', 'arrow', 'eraser'];
  const TOOL_LABELS = { pan: '移動', ruler: '定規', pen: 'ペン', arrow: '矢印', eraser: '消しゴム' };

  function setTool(tool) {
    if (!TOOL_ORDER.includes(tool)) return;
    state.tool = tool;
    state.draftStroke = null;
    // Selection belongs to the pan tool; the eraser uses its own hover cue.
    if (tool !== 'pan' && state.selectedDrawing) {
      state.selectedDrawing = null;
    }
    state.eraseHover = null;
    updateDrawingButtons();
    document.querySelectorAll('.pg-toolbtn[data-tool]').forEach((btn) => {
      const selected = btn.dataset.tool === tool;
      btn.classList.toggle('active', selected);
      btn.setAttribute('aria-pressed', selected ? 'true' : 'false');
      btn.tabIndex = selected ? 0 : -1;
    });
    if (canvas) {
      canvas.style.cursor = tool === 'pan' ? 'grab' : tool === 'eraser' ? 'cell' : 'crosshair';
    }
    announce(`${TOOL_LABELS[tool] || tool}ツールを選択しました。`);
  }

  const toolButtons = Array.from(document.querySelectorAll('.pg-toolbtn[data-tool]'));
  toolButtons.forEach((btn) => {
    btn.onclick = () => setTool(btn.dataset.tool);
    btn.addEventListener('keydown', (event) => {
      if (!['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(event.key)) return;
      event.preventDefault();
      event.stopPropagation();
      const current = TOOL_ORDER.indexOf(btn.dataset.tool);
      let next = current;
      if (event.key === 'ArrowDown') next = (current + 1) % TOOL_ORDER.length;
      else if (event.key === 'ArrowUp') next = (current - 1 + TOOL_ORDER.length) % TOOL_ORDER.length;
      else if (event.key === 'Home') next = 0;
      else if (event.key === 'End') next = TOOL_ORDER.length - 1;
      setTool(TOOL_ORDER[next]);
      const nextBtn = toolButtons.find((b) => b.dataset.tool === TOOL_ORDER[next]);
      if (nextBtn) nextBtn.focus();
    });
  });
  document.querySelectorAll('.pg-swatch').forEach((btn) => {
    btn.onclick = () => {
      state.drawColor = btn.dataset.color;
      document.querySelectorAll('.pg-swatch').forEach((b) => {
        const selected = b === btn;
        b.classList.toggle('active', selected);
        b.setAttribute('aria-pressed', selected ? 'true' : 'false');
      });
    };
  });
  $('btnUndo').onclick = () => { undoDrawing(); };
  $('btnRedo').onclick = () => { redoDrawing(); };
  $('btnClearAll').onclick = () => { clearRoundDrawings(); };
  $('btnDeleteSelected').onclick = () => { deleteSelectedDrawing(); };

  // Scrub bar click/drag + keyboard (role=slider): ←/→ seek 2 s (5 s with
  // Shift), Home/End jump to the round's reset/end so the control works without
  // a pointer. stopPropagation keeps the window shortcut handler from seeking a
  // second time.
  $('scrubBar').addEventListener('pointerdown', (e) => {
    const r = currentRound();
    if (!r) return;
    const rect = $('scrubBar').getBoundingClientRect();
    const frac = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width));
    state.tMs = r.resetMs + frac * (r.endMs - r.resetMs);
    updateURL();
  });
  $('scrubBar').addEventListener('keydown', (e) => {
    const r = currentRound();
    if (!r) return;
    const maxMs = state.bundle ? (state.bundle.durationMs || 0) : 0;
    let next = state.tMs;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      const step = e.shiftKey ? 5000 : 2000;
      next = state.tMs + (e.key === 'ArrowLeft' ? -step : step);
    } else if (e.key === 'Home') {
      next = r.resetMs;
    } else if (e.key === 'End') {
      next = r.endMs;
    } else {
      return;
    }
    e.preventDefault();
    e.stopPropagation();
    state.tMs = Math.max(0, Math.min(maxMs, next));
    syncRoundIndex();
    updateURL();
  });

  // Canvas zoom / pan / tactical drawing / selection / erase
  function zoomBy(factor) {
    state.zoom = Math.max(0.6, Math.min(6.0, state.zoom * factor));
    updateZoomReadout();
  }

  canvas.addEventListener('wheel', (e) => {
    e.preventDefault();
    zoomBy(e.deltaY < 0 ? 1.14 : 1 / 1.14);
  }, { passive: false });

  canvas.addEventListener('pointerdown', (e) => {
    const rect = canvas.getBoundingClientRect();
    const sx = e.clientX - rect.left;
    const sy = e.clientY - rect.top;
    if (state.tool === 'pan') {
      if (!state.bundle) return;
      const hit = hitTestDrawings(sx, sy, rect);
      if (hit) {
        beginSelectionMove(hit, screenToWorldPoint(sx, sy, rect));
        return;
      }
      clearSelection();
      state.dragging = true;
      state.dragLast = { x: e.clientX, y: e.clientY };
      return;
    }
    if (state.tool === 'eraser') {
      if (!state.bundle) return;
      state.erasing = true;
      state.erasePushed = false;
      eraseAt(sx, sy, rect, true);
      state.eraseHover = null;
      return;
    }
    if (!state.bundle) return;
    const pt = screenToWorldPoint(sx, sy, rect);
    state.draftStroke = { kind: state.tool, color: state.drawColor, points: [[pt.x, pt.y], [pt.x, pt.y]] };
  });

  canvas.addEventListener('pointerleave', () => {
    if (state.eraseHover) state.eraseHover = null;
  });

  // Canvas keyboard: pan with the arrows, zoom with +/-. It is a focusable
  // role=img, so a keyboard user can explore the map without a pointer (W-11).
  canvas.addEventListener('keydown', (e) => {
    if (!state.bundle) return;
    const step = e.shiftKey ? 80 : 24;
    let handled = true;
    switch (e.key) {
      case 'ArrowLeft': state.panX -= step; break;
      case 'ArrowRight': state.panX += step; break;
      case 'ArrowUp': state.panY -= step; break;
      case 'ArrowDown': state.panY += step; break;
      case '+': case '=': zoomBy(1.14); break;
      case '-': case '_': zoomBy(1 / 1.14); break;
      default: handled = false;
    }
    if (!handled) return;
    e.preventDefault();
    e.stopPropagation();
  });

  window.addEventListener('pointermove', (e) => {
    if (state.move && state.move.active) {
      const rect = canvas.getBoundingClientRect();
      moveSelectionTo(screenToWorldPoint(e.clientX - rect.left, e.clientY - rect.top, rect));
      return;
    }
    if (state.dragging && state.dragLast) {
      state.panX += e.clientX - state.dragLast.x;
      state.panY += e.clientY - state.dragLast.y;
      state.dragLast = { x: e.clientX, y: e.clientY };
      return;
    }
    if (state.erasing) {
      const rect = canvas.getBoundingClientRect();
      eraseAt(e.clientX - rect.left, e.clientY - rect.top, rect, true);
      state.eraseHover = null;
      return;
    }
    if (state.draftStroke) {
      const rect = canvas.getBoundingClientRect();
      const pt = screenToWorldPoint(e.clientX - rect.left, e.clientY - rect.top, rect);
      if (state.draftStroke.kind === 'pen') {
        const last = state.draftStroke.points[state.draftStroke.points.length - 1];
        if (Math.hypot(pt.x - last[0], pt.y - last[1]) >= PEN_MIN_SEGMENT_CM) {
          state.draftStroke.points.push([pt.x, pt.y]);
        }
      } else {
        state.draftStroke.points[1] = [pt.x, pt.y];
      }
      return;
    }
    if (state.tool === 'eraser' && state.bundle && e.target === canvas) {
      const rect = canvas.getBoundingClientRect();
      state.eraseHover = hitTestDrawings(e.clientX - rect.left, e.clientY - rect.top, rect);
    }
  });

  window.addEventListener('pointercancel', () => {
    if (state.move && state.move.active) {
      endSelectionMove(true);
      return;
    }
    state.dragging = false;
    state.dragLast = null;
    state.erasing = false;
    state.erasePushed = false;
    state.eraseHover = null;
    state.draftStroke = null;
  });

  window.addEventListener('pointerup', () => {
    if (state.move && state.move.active) {
      endSelectionMove(false);
      state.dragging = false;
      state.dragLast = null;
      return;
    }
    state.dragging = false;
    state.dragLast = null;
    if (state.erasing) {
      state.erasing = false;
      state.erasePushed = false;
      state.eraseHover = null;
      return;
    }
    if (!state.draftStroke) return;
    const key = String(state.roundIdx);
    const stroke = state.draftStroke;
    state.draftStroke = null;
    const pts = stroke.points || [];
    if (pts.length >= 2) {
      const length = Math.hypot(pts[pts.length - 1][0] - pts[0][0], pts[pts.length - 1][1] - pts[0][1]);
      if (stroke.kind === 'ruler') {
        if (length < RULER_MIN_LENGTH_CM) return;
        pushDrawingHistory();
        state.rulersByRound[key] = { start: pts[0], end: pts[pts.length - 1] };
      } else {
        if (length < STROKE_MIN_LENGTH_CM) return;
        if (stroke.kind === 'pen' && window.VLReplayWASM && typeof window.VLReplayWASM.simplifyFreehand === 'function') {
          try {
            const rect = canvas.getBoundingClientRect();
            const opts = JSON.stringify({ rotationDeg: state.rotationDeg, zoom: state.zoom, panX: state.panX, panY: state.panY });
            const raw = window.VLReplayWASM.simplifyFreehand(rect.width, rect.height, opts, JSON.stringify(stroke.points));
            const thinned = JSON.parse(raw);
            if (Array.isArray(thinned) && thinned.length >= 2) stroke.points = thinned;
          } catch {}
        }
        pushDrawingHistory();
        if (!state.drawingsByRound[key]) state.drawingsByRound[key] = [];
        state.drawingsByRound[key].push(stroke);
      }
      afterDrawingChange();
    }
  });

  // Keyboard shortcuts. Escape is handled before the text-field guard so it can
  // close the dialog/drawer or cancel a selection even while the search or note
  // input has focus; Ctrl+Z / Ctrl+Shift+Z / Shift+C are backed by the per-round
  // history and the 全消去 command, so the tooltips that name them are true.
  window.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      if ($('pickerModal').classList.contains('open')) { e.preventDefault(); closePicker(); return; }
      if ($('coachDrawer').classList.contains('open')) { e.preventDefault(); $('coachDrawer').classList.remove('open'); resizeCanvas(); return; }
      if (state.move && state.move.active) {
        e.preventDefault();
        endSelectionMove(true);
        return;
      }
      if (state.selectedDrawing) {
        e.preventDefault();
        clearSelection();
        return;
      }
      if (!$('inspector').classList.contains('collapsed')) {
        e.preventDefault();
        state.focusedSlot = -1;
        $('inspector').classList.add('collapsed');
        resizeCanvas();
        return;
      }
    }
    if (e.target && ['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName)) return;
    if ($('pickerModal').classList.contains('open')) return;
    if ((e.key === 'Delete' || e.key === 'Backspace') && state.selectedDrawing) {
      e.preventDefault();
      deleteSelectedDrawing();
      return;
    }
    const mod = e.ctrlKey || e.metaKey;
    if (mod && (e.code === 'KeyZ' || e.key === 'z' || e.key === 'Z')) {
      e.preventDefault();
      if (e.shiftKey) redoDrawing(); else undoDrawing();
      return;
    }
    if (mod && (e.code === 'KeyY' || e.key === 'y' || e.key === 'Y')) {
      e.preventDefault();
      redoDrawing();
      return;
    }
    if (mod || e.altKey) return;
    if (e.shiftKey && e.code === 'KeyC') { e.preventDefault(); $('btnClearAll').click(); return; }
    if (e.code === 'Space') { e.preventDefault(); $('btnPlay').click(); }
    else if (e.key === 'ArrowLeft') { state.tMs = Math.max(0, state.tMs - (e.shiftKey ? 5000 : 2000)); syncRoundIndex(); }
    else if (e.key === 'ArrowRight' && state.bundle) { state.tMs = Math.min(state.bundle.durationMs, state.tMs + (e.shiftKey ? 5000 : 2000)); syncRoundIndex(); }
    else if (e.key === '[') $('btnPrevR').click();
    else if (e.key === ']') $('btnNextR').click();
    else if (e.code === 'KeyR') $('btnRotate').click();
    else if (e.code === 'KeyV') setTool('pan');
    else if (e.code === 'KeyM') setTool('ruler');
    else if (e.code === 'KeyD') setTool('pen');
    else if (e.code === 'KeyA') setTool('arrow');
    else if (e.code === 'KeyE') setTool('eraser');
  });

  window.addEventListener('popstate', () => {
    const params = new URLSearchParams(window.location.search);
    const replay = params.get('replay');
    if (!replay) return;
    const round = params.get('round') ? parseInt(params.get('round'), 10) - 1 : undefined;
    const t = params.get('t') ? parseFloat(params.get('t')) : undefined;
    openReplay(replay, round, t);
  });

  (async () => {
    observeStageSize();
    observeDockHeight();
    resizeCanvas();
    updateZoomReadout();
    updateDrawingButtons();
    renderIngestJobs();
    if (canvas) canvas.style.cursor = 'grab';
    try {
      await bootWASM();
      await Promise.all([loadMetadata(), refreshReplays()]);
      $('bootMsg').textContent = '準備完了';
      $('btnEmptyLibrary').style.display = 'inline-flex';

      const params = new URLSearchParams(window.location.search);
      const qReplay = params.get('replay');
      const qRound = params.get('round') ? parseInt(params.get('round'), 10) - 1 : undefined;
      const qT = params.get('t') ? parseFloat(params.get('t')) : undefined;
      if (qReplay) {
        await openReplay(qReplay, qRound, qT);
      } else if (state.replays.length > 0) {
        await openReplay(state.replays[0].id);
      }
    } catch (err) {
      $('bootMsg').textContent = `起動エラー: ${err}`;
    }
    requestAnimationFrame(tick);
  })();
})();
