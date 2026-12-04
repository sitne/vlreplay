#!/usr/bin/env node
// Browser checks for the Web viewer (Web F): canvas type floor / death-marker
// shape / high-DPI, library rename two-step delete filters and keyboard focus,
// 44 px targets, no dead tabs, reduced motion, control contrast and clipping at
// 1440 / 768 / 600.
//
// Usage:
//   npm i -g playwright                 # once; a browser via `playwright install chromium`
//   node tools/webui-check.mjs --base-url http://127.0.0.1:8765
//   node tools/webui-check.mjs --base-url http://127.0.0.1:8812 --mutations
//
// Read-only by default: the rename/delete checks press Escape/cancel so a real
// library is never changed. --mutations additionally saves a rename, restores
// it, and deletes one replay, so only pass it for an instance whose data dir is
// disposable (e.g. VLREPLAY_DATA_DIR pointed at a temp copy).
//
// Options: --base-url URL, --replay ID, --round N, --t MS, --mutations,
//          --screenshots DIR.
import { createRequire } from 'node:module';
import { execSync } from 'node:child_process';
import path from 'node:path';
import fs from 'node:fs';

async function loadPlaywright() {
  try {
    return await import('playwright');
  } catch {
    try {
      const root = execSync('npm root -g', { encoding: 'utf8' }).trim();
      const req = createRequire(path.join(root, 'noop.js'));
      return req('playwright');
    } catch (err) {
      console.error('webui-check: playwright is not installed. Run `npm i -g playwright` and `playwright install chromium`.');
      console.error(String(err && err.message ? err.message : err));
      process.exit(2);
    }
  }
}

const argv = process.argv.slice(2);
function option(name, fallback) {
  const index = argv.indexOf(`--${name}`);
  return index >= 0 && argv[index + 1] ? argv[index + 1] : fallback;
}
const baseUrl = option('base-url', process.env.WEBUI_BASE_URL || 'http://127.0.0.1:8765');
const replayId = option('replay', process.env.WEBUI_REPLAY || '');
const round = option('round', '6');
const tMs = option('t', '760000');
const allowMutations = argv.includes('--mutations');
const shotDir = option('screenshots', '');
if (shotDir) fs.mkdirSync(shotDir, { recursive: true });

const url = replayId
  ? `${baseUrl}/?replay=${encodeURIComponent(replayId)}&round=${round}&t=${tMs}`
  : `${baseUrl}/`;

const results = { failures: [], notes: [], checks: [] };
function pass(name, detail) {
  results.checks.push({ name, pass: true, detail: detail || '' });
}
function fail(name, detail) {
  results.failures.push({ name, detail: detail == null ? '' : String(detail) });
  results.checks.push({ name, pass: false, detail: detail == null ? '' : String(detail) });
}
function ok(name, condition, detail) {
  if (condition) pass(name, detail);
  else fail(name, detail);
}
function note(text) {
  results.notes.push(text);
}

// --- contrast helpers (WCAG 2.x relative luminance) ------------------------

function parseColor(value) {
  const match = /rgba?\(([^)]+)\)/.exec(value || '');
  if (!match) return null;
  const parts = match[1].split(/[,/ ]+/).filter(Boolean).map(Number);
  return { r: parts[0], g: parts[1], b: parts[2], a: parts.length > 3 ? parts[3] : 1 };
}
function channel(v) {
  const c = Math.max(0, Math.min(1, v / 255));
  return c <= 0.04045 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
}
function luminance(c) {
  return 0.2126 * channel(c.r) + 0.7152 * channel(c.g) + 0.0722 * channel(c.b);
}
function contrast(a, b) {
  const la = luminance(a);
  const lb = luminance(b);
  const hi = Math.max(la, lb);
  const lo = Math.min(la, lb);
  return (hi + 0.05) / (lo + 0.05);
}
function composite(fg, bg) {
  const a = fg.a == null ? 1 : fg.a;
  return {
    r: fg.r * a + bg.r * (1 - a),
    g: fg.g * a + bg.g * (1 - a),
    b: fg.b * a + bg.b * (1 - a),
    a: 1,
  };
}

// effectiveBackground composites the ancestor backgrounds behind an element so
// an rgba panel is measured over the page instead of against transparency.
const effectiveBackgroundFn = function (el) {
  const layers = [];
  let node = el;
  while (node && node !== document.documentElement) {
    const bg = getComputedStyle(node).backgroundColor;
    const match = /rgba?\(([^)]+)\)/.exec(bg || '');
    if (match) {
      const parts = match[1].split(/[,/ ]+/).filter(Boolean).map(Number);
      const alpha = parts.length > 3 ? parts[3] : 1;
      if (alpha > 0) layers.push({ r: parts[0], g: parts[1], b: parts[2], a: alpha });
    }
    node = node.parentElement;
  }
  layers.push({ r: 8, g: 6, b: 15, a: 1 }); // --bg-deep
  let color = layers.pop();
  while (layers.length) color = composite(layers.pop(), color);
  return color;
};

async function newPage(browser, viewport, deviceScaleFactor = 1) {
  const context = await browser.newContext({
    viewport,
    deviceScaleFactor,
    reducedMotion: 'no-preference',
  });
  const page = await context.newPage();
  const consoleErrors = [];
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text());
  });
  page.on('pageerror', (err) => consoleErrors.push(String(err)));
  return { context, page, consoleErrors };
}

async function openViewer(browser, viewport, deviceScaleFactor = 1) {
  const { context, page, consoleErrors } = await newPage(browser, viewport, deviceScaleFactor);
  await page.goto(url, { waitUntil: 'networkidle' });
  await page.waitForFunction(
    () => window.VLReplayWASM && document.querySelector('#replayCanvas').width > 100,
    null,
    { timeout: 30000 },
  );
  await page.waitForTimeout(900);
  return { context, page, consoleErrors };
}

function geometry(page) {
  return page.evaluate(() => {
    const box = (sel) => {
      const el = document.querySelector(sel);
      if (!el) return null;
      const r = el.getBoundingClientRect();
      return { left: r.left, top: r.top, right: r.right, bottom: r.bottom, w: r.width, h: r.height };
    };
    const rail = document.querySelector('.pg-toolrail');
    const railRect = rail.getBoundingClientRect();
    const railChildren = [...rail.children].map((el) => {
      const r = el.getBoundingClientRect();
      return { cls: el.className || el.id, w: r.width, h: r.height, bottom: r.bottom };
    });
    return {
      vw: innerWidth,
      vh: innerHeight,
      scrollWidth: document.documentElement.scrollWidth,
      topbar: box('.pg-topbar'),
      hud: box('.pg-hud-strip'),
      stage: box('#mapStage'),
      rail: box('.pg-toolrail'),
      dock: box('.pg-dock'),
      rounds: box('.pg-rounds'),
      scrub: box('.pg-scrub-wrap'),
      controls: box('.pg-controls'),
      railChildren,
      railScrollHeight: rail.scrollHeight,
      railClientHeight: rail.clientHeight,
      canvas: (() => {
        const c = document.querySelector('#replayCanvas');
        return { width: c.width, height: c.height, cssW: c.getBoundingClientRect().width, cssH: c.getBoundingClientRect().height };
      })(),
      dpr: devicePixelRatio,
    };
  });
}

function canvasMetrics(page) {
  return page.evaluate(() => {
    const stage = document.getElementById('mapStage').getBoundingClientRect();
    return JSON.parse(window.VLReplayWASM.canvasMetrics(stage.width, stage.height, '{}'));
  });
}

function tinyText(page) {
  return page.evaluate(() => {
    const out = [];
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const node = walker.currentNode;
      const text = (node.textContent || '').trim();
      if (!text) continue;
      const el = node.parentElement;
      if (!el || el.closest('.sr-only')) continue;
      if (el.tagName === 'CANVAS' || el.tagName === 'SCRIPT' || el.tagName === 'STYLE') continue;
      const style = getComputedStyle(el);
      if (style.display === 'none' || style.visibility === 'hidden') continue;
      const rect = el.getBoundingClientRect();
      if (rect.width === 0 || rect.height === 0) continue;
      const size = parseFloat(style.fontSize);
      if (!(size >= 12)) out.push({ tag: el.tagName, cls: String(el.className), text: text.slice(0, 24), size: style.fontSize });
    }
    return out;
  });
}

function clippedControls(page) {
  return page.evaluate(() => {
    const out = [];
    const selectors = ['.pg-btn', '.pg-chip', '.pg-rowbtn', '.pg-rtile', '.pg-pcard', '.pg-toggle', '.pg-panel-title'];
    for (const sel of selectors) {
      for (const el of document.querySelectorAll(sel)) {
        if (el.closest('.sr-only')) continue;
        const rect = el.getBoundingClientRect();
        if (rect.width === 0 || rect.height === 0) continue;
        const clipped = el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 2;
        if (clipped) out.push({ sel, text: (el.textContent || '').trim().slice(0, 24), w: rect.width, h: rect.height });
      }
    }
    return out;
  });
}

async function measureTargets(page) {
  return page.evaluate(() => {
    const sizes = {};
    const add = (key, el) => {
      if (!el) return;
      const r = el.getBoundingClientRect();
      sizes[key] = { w: Math.round(r.width), h: Math.round(r.height) };
    };
    add('tool', document.querySelector('.pg-toolbtn[data-tool="pan"]'));
    add('railAction', document.querySelector('.pg-toolrail .pg-actionbtn'));
    add('btn', document.querySelector('#btnLibrary'));
    add('swatch', document.querySelector('.pg-swatch'));
    add('roundTile', document.querySelector('.pg-rtile'));
    add('playerCard', document.querySelector('.pg-pcard'));
    add('zoomReadout', document.querySelector('#zoomReadout'));
    return sizes;
  });
}

// --- main -----------------------------------------------------------------

const { chromium } = await loadPlaywright();
const browser = await chromium.launch();

// 1. Layout, clipping, canvas metrics and targets at the three viewports.
for (const viewport of [
  { width: 1440, height: 900 },
  { width: 768, height: 900 },
  { width: 600, height: 900 },
]) {
  const label = `${viewport.width}px`;
  const { context, page, consoleErrors } = await openViewer(browser, viewport);
  const geo = await geometry(page);
  const metrics = await canvasMetrics(page);

  ok(`${label}: no horizontal overflow`, geo.scrollWidth <= geo.vw + 1, `scrollWidth=${geo.scrollWidth} vw=${geo.vw}`);
  for (const [name, box] of Object.entries({ topbar: geo.topbar, hud: geo.hud, stage: geo.stage, rail: geo.rail, dock: geo.dock })) {
    ok(
      `${label}: ${name} fits the viewport`,
      box && box.left >= -1 && box.right <= geo.vw + 1 && box.top >= -1 && box.bottom <= geo.vh + 1,
      box ? `rect=${Math.round(box.left)},${Math.round(box.top)} ${Math.round(box.w)}x${Math.round(box.h)}` : 'missing',
    );
  }
  ok(`${label}: canvas buffer matches the stage (high-DPI)`,
    Math.abs(geo.canvas.width - Math.round(geo.stage.w * geo.dpr)) <= 1 && Math.abs(geo.canvas.height - Math.round(geo.stage.h * geo.dpr)) <= 1,
    `canvas=${geo.canvas.width}x${geo.canvas.height} stage=${Math.round(geo.stage.w)}x${Math.round(geo.stage.h)} dpr=${geo.dpr}`);
  ok(`${label}: rail keeps every command above the fold`,
    geo.railScrollHeight <= geo.railClientHeight + 1 && geo.railChildren.every((child) => child.bottom <= geo.rail.bottom + 1),
    `scroll=${geo.railScrollHeight}/${geo.railClientHeight}`);
  ok(`${label}: chrome text controls are not clipped`, (await clippedControls(page)).length === 0, JSON.stringify(await clippedControls(page)));
  ok(`${label}: no visible text below 12px`, (await tinyText(page)).length === 0, JSON.stringify(await tinyText(page)));
  ok(`${label}: control borders are >=3:1`, await page.evaluate(() => {
    const list = ['.pg-btn', '.pg-toolbtn', '.pg-swatch', '.pg-rtile', '.pg-pcard', '.pg-scrub-wrap', '.pg-scorebox'];
    for (const sel of list) {
      const el = document.querySelector(sel);
      if (!el) return { sel, ok: false, detail: 'missing' };
      const style = getComputedStyle(el);
      const border = /rgba?\(([^)]+)\)/.exec(style.borderTopColor || '');
      if (!border) return { sel, ok: false, detail: 'no border colour' };
      const parts = border[1].split(/[,/ ]+/).filter(Boolean).map(Number);
      const alpha = parts.length > 3 ? parts[3] : 1;
      let bg = null;
      let node = el.parentElement;
      const layers = [];
      while (node && node !== document.documentElement) {
        const m = /rgba?\(([^)]+)\)/.exec(getComputedStyle(node).backgroundColor || '');
        if (m) {
          const p = m[1].split(/[,/ ]+/).filter(Boolean).map(Number);
          const a = p.length > 3 ? p[3] : 1;
          if (a > 0) layers.push({ r: p[0], g: p[1], b: p[2], a });
        }
        node = node.parentElement;
      }
      bg = layers.pop() || { r: 8, g: 6, b: 15, a: 1 };
      while (layers.length) {
        const top = layers.pop();
        bg = { r: top.r * top.a + bg.r * (1 - top.a), g: top.g * top.a + bg.g * (1 - top.a), b: top.b * top.a + bg.b * (1 - top.a), a: 1 };
      }
      const borderColor = alpha < 1
        ? { r: parts[0] * alpha + bg.r * (1 - alpha), g: parts[1] * alpha + bg.g * (1 - alpha), b: parts[2] * alpha + bg.b * (1 - alpha) }
        : { r: parts[0], g: parts[1], b: parts[2] };
      const lum = (c) => {
        const ch = (v) => {
          const x = Math.max(0, Math.min(1, v / 255));
          return x <= 0.04045 ? x / 12.92 : Math.pow((x + 0.055) / 1.055, 2.4);
        };
        return 0.2126 * ch(c.r) + 0.7152 * ch(c.g) + 0.0722 * ch(c.b);
      };
      const la = lum(borderColor);
      const lb = lum(bg);
      const ratio = (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
      if (ratio < 3) return { sel, ok: false, detail: `${ratio.toFixed(2)}:1` };
    }
    return { ok: true };
  }));

  // Canvas type floor, marker shapes and spike labels come from the renderer
  // itself through the read-only metrics hook.
  const minKeys = ['namePx', 'hpPx', 'rulerPx', 'spikePx', 'scaleBarPx', 'calloutPx', 'siteLetterPx'];
  ok(`${label}: canvas text is >=12px`, minKeys.every((key) => metrics[key] >= 12), JSON.stringify(Object.fromEntries(minKeys.map((k) => [k, metrics[k]]))));
  ok(`${label}: canvas name/ruler labels are 13-14px+`, metrics.namePx >= 13 && metrics.rulerPx >= 13, `name=${metrics.namePx} ruler=${metrics.rulerPx}`);
  ok(`${label}: canvas font names the delivered UI stack`,
    !/inter/i.test(metrics.fontFamily) && /Segoe UI/.test(metrics.fontFamily) && /system-ui/.test(metrics.fontFamily),
    metrics.fontFamily);
  ok(`${label}: death markers encode the team as a shape`,
    metrics.markerShapes.defender !== metrics.markerShapes.attacker &&
      metrics.markerShapes.defender !== metrics.markerShapes.unknown &&
      metrics.markerShapes.attacker !== metrics.markerShapes.unknown,
    JSON.stringify(metrics.markerShapes));
  ok(`${label}: spike labels exist and are tagged`,
    metrics.spikeLabels.planted === 'SPIKE' && metrics.spikeLabels.planting === '設置中' && metrics.spikeLabels.defusing === '解除中',
    JSON.stringify(metrics.spikeLabels));

  const targets = await measureTargets(page);
  if (viewport.width > 900) {
    ok(`${label}: tool targets are 44x44`, targets.tool && targets.tool.w >= 44 && targets.tool.h >= 44, JSON.stringify(targets.tool));
    ok(`${label}: rail command targets are 44x44`, targets.railAction && targets.railAction.w >= 44 && targets.railAction.h >= 44, JSON.stringify(targets.railAction));
    ok(`${label}: chrome buttons are 44px tall`, targets.btn && targets.btn.h >= 44, JSON.stringify(targets.btn));
  } else {
    // The narrow ladder is the documented compact exception: it cannot grow the
    // fixed rail without hiding 全消去 / 表示リセット, so it keeps 40 px tools.
    ok(`${label}: compact tool targets are >=40px`, targets.tool && targets.tool.w >= 40 && targets.tool.h >= 40, JSON.stringify(targets.tool));
    note(`${label}: compact ladder (tools ${targets.tool.w}x${targets.tool.h}, chrome ${targets.btn.h}px tall) — documented exception in web.css`);
  }
  // Documented chip/round-tile exceptions still meet the WCAG 24 px minimum.
  ok(`${label}: swatch chip >=24px`, targets.swatch && targets.swatch.w >= 24 && targets.swatch.h >= 24, JSON.stringify(targets.swatch));
  ok(`${label}: round tile >=24px`, targets.roundTile && targets.roundTile.w >= 24 && targets.roundTile.h >= 24, JSON.stringify(targets.roundTile));
  ok(`${label}: no browser console errors`, consoleErrors.length === 0, consoleErrors.join(' | '));

  // Library: 44px management controls + keyboard filters/rename/delete.
  await page.click('#btnLibrary');
  await page.waitForSelector('#pickerModal.open', { timeout: 5000 });
  ok(`${label}: library opens with focus in search`, await page.evaluate(() => document.activeElement && document.activeElement.id === 'pickerSearch'));
  if (viewport.width > 900) {
    const dialogTargets = await page.evaluate(() => {
      const box = (el) => {
        if (!el) return null;
        const r = el.getBoundingClientRect();
        return { w: Math.round(r.width), h: Math.round(r.height) };
      };
      return {
        search: box(document.querySelector('#pickerSearch')),
        chip: box(document.querySelector('.pg-chip')),
        row: box(document.querySelector('.pg-replay-row')),
        rename: box(document.querySelector('.pg-rowbtn[data-action="rename"]')),
        del: box(document.querySelector('.pg-rowbtn[data-action="delete"]')),
      };
    });
    ok(`${label}: library search is 44px tall`, dialogTargets.search && dialogTargets.search.h >= 44, JSON.stringify(dialogTargets.search));
    ok(`${label}: filter chips are 44px tall`, dialogTargets.chip && dialogTargets.chip.h >= 44, JSON.stringify(dialogTargets.chip));
    ok(`${label}: library rows are 44px tall`, dialogTargets.row && dialogTargets.row.h >= 44, JSON.stringify(dialogTargets.row));
    ok(`${label}: rename/delete row actions are 44x44`, dialogTargets.rename && dialogTargets.rename.h >= 44 && dialogTargets.del && dialogTargets.del.h >= 44, JSON.stringify({ rename: dialogTargets.rename, del: dialogTargets.del }));
  }
  const filters = await page.evaluate(() => {
    const chips = [...document.querySelectorAll('.pg-chip[data-source]')].map((el) => ({
      source: el.dataset.source || '',
      pressed: el.getAttribute('aria-pressed'),
      count: Number((el.querySelector('.pg-chip-count') || {}).textContent || 0),
    }));
    return { chips, count: (document.querySelector('#pickerCount') || {}).textContent };
  });
  ok(`${label}: four source filter chips with counts`,
    filters.chips.length === 4 && filters.chips[0].pressed === 'true' && filters.chips.every((chip) => Number.isFinite(chip.count)),
    JSON.stringify(filters));
  ok(`${label}: library shows a result count`, /\d+ \/ \d+ 件/.test(filters.count || ''), filters.count);
  // Keyboard filter: focus the VRF chip and press Enter.
  const vrfChip = page.locator('.pg-chip[data-source="vlrr"]');
  await vrfChip.focus();
  await page.keyboard.press('Enter');
  await page.waitForTimeout(120);
  const filtered = await page.evaluate(() => {
    const rows = [...document.querySelectorAll('.pg-replay-row')].map((el) => el.getAttribute('aria-label') || '');
    const pressed = document.querySelector('.pg-chip[data-source="vlrr"]').getAttribute('aria-pressed');
    return {
      rows,
      pressed,
      empty: (document.querySelector('.pg-picker-empty') || {}).textContent || '',
      active: document.activeElement && document.activeElement.className,
      count: (document.querySelector('#pickerCount') || {}).textContent,
    };
  });
  ok(`${label}: VRF filter chip is keyboard operable and stays focused`,
    filtered.pressed === 'true' && /pg-chip/.test(filtered.active || '') && filtered.rows.every((row) => row.includes('VRF')),
    JSON.stringify(filtered));
  if (filtered.rows.length === 0) {
    ok(`${label}: filtered-empty state explains itself`, filtered.empty.includes('一致するリプレイがありません'), filtered.empty);
  }
  // Reset to すべて.
  await page.locator('.pg-chip[data-source=""]').focus();
  await page.keyboard.press('Enter');
  await page.waitForTimeout(120);

  // Inline rename: Enter opens the editor with focus, Escape cancels and
  // restores focus to the rename button. Nothing is written in read-only mode.
  const firstRename = page.locator('.pg-replay-item').first().locator('.pg-rowbtn[data-action="rename"]');
  const titleBefore = await page.locator('.pg-replay-item').first().locator('.pg-replay-title').textContent();
  await firstRename.focus();
  await page.keyboard.press('Enter');
  await page.waitForTimeout(120);
  const renameState = await page.evaluate(() => {
    const input = document.querySelector('.pg-rename-input');
    return {
      hasInput: !!input,
      focused: !!input && document.activeElement === input,
      value: input ? input.value : '',
      label: input ? input.getAttribute('aria-label') : '',
    };
  });
  ok(`${label}: rename editor opens focused`,
    renameState.hasInput && renameState.focused && /新しい名前/.test(renameState.label),
    JSON.stringify(renameState));
  await page.keyboard.press('Escape');
  await page.waitForTimeout(120);
  const afterEscape = await page.evaluate(() => {
    const item = document.querySelector('.pg-replay-item');
    const rename = item && item.querySelector('.pg-rowbtn[data-action="rename"]');
    return {
      hasInput: !!document.querySelector('.pg-rename-input'),
      focusedAction: document.activeElement && document.activeElement.dataset ? document.activeElement.dataset.action : '',
      title: item && item.querySelector('.pg-replay-title') ? item.querySelector('.pg-replay-title').textContent : '',
    };
  });
  ok(`${label}: Escape cancels rename, keeps title and focus`,
    !afterEscape.hasInput && afterEscape.focusedAction === 'rename' && afterEscape.title === titleBefore,
    JSON.stringify({ afterEscape, titleBefore }));

  // Two-step delete: arming shows a confirmation + danger styling and moves
  // focus to 削除する; 取消 keeps the row and returns focus to 削除.
  const firstDelete = page.locator('.pg-replay-item').first().locator('.pg-rowbtn[data-action="delete"]');
  const rowCountBefore = await page.locator('.pg-replay-item').count();
  await firstDelete.focus();
  await page.keyboard.press('Enter');
  await page.waitForTimeout(120);
  const confirmState = await page.evaluate(() => {
    const box = document.querySelector('.pg-replay-delete-confirm');
    const yes = document.querySelector('.pg-rowbtn[data-action="delete-confirm"]');
    const active = document.activeElement;
    return {
      hasBox: !!box,
      text: box ? box.textContent : '',
      yesClass: yes ? yes.className : '',
      yesFocused: !!yes && active === yes,
      style: yes ? getComputedStyle(yes).backgroundColor : '',
    };
  });
  ok(`${label}: delete needs a second dangerous step`,
    confirmState.hasBox && confirmState.text.includes('削除しますか？') && /confirm/.test(confirmState.yesClass) && confirmState.yesFocused && confirmState.style !== 'rgba(0, 0, 0, 0)',
    JSON.stringify(confirmState));
  const cancelDelete = page.locator('.pg-rowbtn[data-action="delete-cancel"]');
  await cancelDelete.focus();
  await page.keyboard.press('Enter');
  await page.waitForTimeout(150);
  const afterCancel = await page.evaluate(() => ({
    rows: document.querySelectorAll('.pg-replay-item').length,
    focusedAction: document.activeElement && document.activeElement.dataset ? document.activeElement.dataset.action : '',
    hasConfirm: !!document.querySelector('.pg-replay-delete-confirm'),
  }));
  ok(`${label}: 取消 keeps the replay and restores focus`,
    !afterCancel.hasConfirm && afterCancel.focusedAction === 'delete',
    JSON.stringify(afterCancel));
  ok(`${label}: cancel did not change the row count`, afterCancel.rows === rowCountBefore, `${afterCancel.rows} vs ${rowCountBefore}`);

  // No dead tabs / unimplemented surface labels anywhere.
  const dead = await page.evaluate(() => {
    const text = document.body.innerText;
    return {
      tabs: document.querySelectorAll('[role="tab"], [role="tablist"], .pg-tab').length,
      hypothesis: ['仮説', 'コーチングメモ', '戦術分析', 'スライド'].filter((word) => text.includes(word)),
    };
  });
  ok(`${label}: no dead tabs`, dead.tabs === 0, `tabs=${dead.tabs}`);
  ok(`${label}: no unimplemented surface labels`, dead.hypothesis.length === 0, JSON.stringify(dead.hypothesis));
  await page.keyboard.press('Escape');
  await page.waitForTimeout(120);
  ok(`${label}: Escape returns focus to the library button`,
    await page.evaluate(() => document.activeElement && document.activeElement.id === 'btnLibrary'));

  // Memo drawer is a real surface (notes list/empty state, record button).
  await page.click('#btnCoach');
  await page.waitForTimeout(150);
  const drawer = await page.evaluate(() => ({
    open: document.querySelector('#coachDrawer').classList.contains('open'),
    title: (document.querySelector('#coachDrawer .pg-panel-title') || {}).textContent || '',
    record: !!(document.querySelector('#btnAddNote') && document.querySelector('#noteInput')),
    empty: (document.querySelector('.pg-notes-empty') || {}).textContent || '',
    rows: document.querySelectorAll('.pg-note-row').length,
    deletes: document.querySelectorAll('.pg-note-delete').length,
    tabs: document.querySelectorAll('#coachDrawer [role="tab"]').length,
  }));
  ok(`${label}: memo drawer is real and tab-free`,
    drawer.open && drawer.title.includes('メモ') && drawer.record && drawer.tabs === 0,
    JSON.stringify(drawer));
  ok(`${label}: memo empty state or delete affordances exist`,
    drawer.empty.includes('メモはまだありません') || drawer.rows === drawer.deletes,
    JSON.stringify(drawer));
  await page.keyboard.press('Escape');
  await page.waitForTimeout(100);

  // Toast anchored above the dock (W-15).
  await page.click('#btnShare');
  await page.waitForTimeout(250);
  const toast = await page.evaluate(() => {
    const el = document.querySelector('#toast');
    const dock = document.querySelector('.pg-dock');
    const t = el.getBoundingClientRect();
    const d = dock.getBoundingClientRect();
    return {
      shown: el.classList.contains('show'),
      bottom: t.bottom,
      dockTop: d.top,
      role: el.getAttribute('role'),
      live: el.getAttribute('aria-live'),
    };
  });
  ok(`${label}: toast sits above the dock`, toast.shown && toast.bottom <= toast.dockTop - 4, JSON.stringify(toast));
  ok(`${label}: toast is a polite live status`, toast.role === 'status' && toast.live === 'polite', JSON.stringify(toast));

  if (shotDir) {
    await page.screenshot({ path: path.join(shotDir, `web-f-${viewport.width}.png`) });
    await page.locator('#mapStage').screenshot({ path: path.join(shotDir, `web-f-canvas-${viewport.width}.png`) });
    await page.click('#btnLibrary');
    await page.waitForTimeout(200);
    await page.screenshot({ path: path.join(shotDir, `web-f-library-${viewport.width}.png`) });
    await page.keyboard.press('Escape');
  }

  await context.close();
}

// 2. High-DPI: the backing store follows the stage box at dpr 2 and 3, and the
// canvas label sizes do not change with the device pixel ratio (CSS px only).
for (const dpr of [2, 3]) {
  const { context, page, consoleErrors } = await openViewer(browser, { width: 1280, height: 900 }, dpr);
  const geo = await geometry(page);
  const metrics = await canvasMetrics(page);
  ok(`dpr ${dpr}: canvas buffer matches the stage`, Math.abs(geo.canvas.width - Math.round(geo.stage.w * dpr)) <= 1 && Math.abs(geo.canvas.height - Math.round(geo.stage.h * dpr)) <= 1, `canvas=${geo.canvas.width}x${geo.canvas.height} stage=${Math.round(geo.stage.w)}x${Math.round(geo.stage.h)}`);
  ok(`dpr ${dpr}: canvas text stays at the CSS px floor`, ['namePx', 'hpPx', 'rulerPx', 'calloutPx'].every((key) => metrics[key] >= 12), JSON.stringify({ name: metrics.namePx, hp: metrics.hpPx, ruler: metrics.rulerPx }));
  ok(`dpr ${dpr}: no console errors`, consoleErrors.length === 0, consoleErrors.join(' | '));
  await context.close();
}

// 3. Reduced motion: the live transitions/transforms switch off.
{
  const { context, page } = await openViewer(browser, { width: 1440, height: 900 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.waitForTimeout(100);
  const reduced = await page.evaluate(() => {
    const styles = ['.pg-btn', '.pg-toolbtn', '.pg-swatch', '.pg-pcard', '.pg-rtile'].map((sel) => {
      const el = document.querySelector(sel);
      return el ? getComputedStyle(el).transitionDuration : null;
    });
    const active = document.querySelector('.pg-swatch.active');
    return { styles, transform: active ? getComputedStyle(active).transform : null };
  });
  ok('reduced motion: transitions are disabled', reduced.styles.every((v) => v === '0s' || v === '0s, 0s'), JSON.stringify(reduced.styles));
  ok('reduced motion: selection scale is disabled', reduced.transform === 'none' || reduced.transform === 'matrix(1, 0, 0, 1, 0, 0)', reduced.transform);
  await context.close();
}

// 4. Optional mutations: only for a disposable data dir. Rename saves through
// the title API and is restored; a non-current replay is deleted in two steps.
if (allowMutations) {
  const { context, page } = await openViewer(browser, { width: 1440, height: 900 });
  await page.click('#btnLibrary');
  await page.waitForSelector('#pickerModal.open');
  const items = await page.evaluate(() => [...document.querySelectorAll('.pg-replay-item')].map((el) => ({
    id: el.dataset.replayId,
    title: el.querySelector('.pg-replay-title') ? el.querySelector('.pg-replay-title').textContent : '',
  })));
  if (items.length < 1) {
    fail('mutations: library has a replay to manage', 'empty library');
  } else {
    const target = items[0];
    const newTitle = 'webui-check タイトル';
    await page.locator('.pg-replay-item').first().locator('.pg-rowbtn[data-action="rename"]').click();
    await page.waitForSelector('.pg-rename-input');
    await page.locator('.pg-rename-input').fill(newTitle);
    await page.keyboard.press('Enter');
    await page.waitForTimeout(400);
    const renamed = await page.evaluate(() => {
      const item = document.querySelector('.pg-replay-item');
      return {
        title: item && item.querySelector('.pg-replay-title') ? item.querySelector('.pg-replay-title').textContent : '',
        focused: document.activeElement && document.activeElement.dataset ? document.activeElement.dataset.action : '',
      };
    });
    ok('mutations: rename saves on Enter', renamed.title === newTitle, JSON.stringify(renamed));
    ok('mutations: rename returns focus to the row action', renamed.focused === 'rename', renamed.focused);
    const api = await page.evaluate(async (id) => {
      const resp = await fetch(`/api/replays/${encodeURIComponent(id)}/title`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ title: '' }),
      });
      return resp.ok;
    }, target.id);
    ok('mutations: rename restored through the title API', api === true);

    if (items.length > 1) {
      const victim = items[items.length - 1];
      await page.locator('.pg-replay-item').last().locator('.pg-rowbtn[data-action="delete"]').click();
      await page.waitForSelector('.pg-replay-delete-confirm');
      await page.locator('.pg-rowbtn[data-action="delete-confirm"]').click();
      await page.waitForTimeout(600);
      const afterDelete = await page.evaluate((id) => ({
        rows: [...document.querySelectorAll('.pg-replay-item')].map((el) => el.dataset.replayId),
        gone: !document.querySelector(`.pg-replay-item[data-replay-id="${id}"]`),
      }), victim.id);
      ok('mutations: two-step delete removes the replay', afterDelete.gone && !afterDelete.rows.includes(victim.id), JSON.stringify(afterDelete.rows));
      const goneApi = await page.evaluate(async (id) => {
        const resp = await fetch(`/api/replays/${encodeURIComponent(id)}`);
        return resp.status;
      }, victim.id);
      ok('mutations: deleted replay is gone from the API', goneApi === 404, String(goneApi));
    } else {
      note('mutations: only one replay — delete step skipped');
    }

    // Memo add/delete on the disposable instance (W-13): the drawer is a real
    // notes surface, not an append-only log.
    await page.keyboard.press('Escape');
    await page.waitForTimeout(100);
    await page.click('#btnCoach');
    await page.waitForSelector('#coachDrawer.open');
    await page.fill('#noteInput', 'webui-check memo');
    await page.click('#btnAddNote');
    await page.waitForTimeout(300);
    const memo = await page.evaluate(() => {
      const del = document.querySelector('.pg-note-delete');
      const r = del ? del.getBoundingClientRect() : null;
      return {
        rows: document.querySelectorAll('.pg-note-row').length,
        hasDelete: !!del,
        deleteW: r ? Math.round(r.width) : 0,
        deleteH: r ? Math.round(r.height) : 0,
      };
    });
    ok('mutations: memo add creates a row with a delete control', memo.rows >= 1 && memo.hasDelete, JSON.stringify(memo));
    ok('mutations: memo delete target is 44x44', memo.deleteW >= 44 && memo.deleteH >= 44, JSON.stringify(memo));
    await page.locator('.pg-note-delete').first().click();
    await page.waitForTimeout(350);
    const memoAfter = await page.evaluate(() => ({ rows: document.querySelectorAll('.pg-note-row').length }));
    ok('mutations: memo delete removes the row', memoAfter.rows < memo.rows, JSON.stringify(memoAfter));
  }
  await context.close();
} else {
  note('mutation checks skipped (pass --mutations against a disposable data dir)');
}

await browser.close();
results.notes.unshift(`base URL: ${baseUrl}${replayId ? ` (replay ${replayId})` : ''}`);
console.log(JSON.stringify(results, null, 2));
process.exit(results.failures.length === 0 ? 0 : 1);
