// Capture a continuous run of frames from the standalone v2t HTML5 viewer.
//
// Usage:
//   node capture_viewer.js <viewer.html> <roundIdx0> <startMs> <endMs> <fps> <outDir> [size=1000]
//
// roundIdx0 is the 0-based option index in the viewer's round selector.
// startMs/endMs use the viewer scrubber's time base (round start at
// freezetimeEndT, i.e. 28600 for the official matches). End is clamped to
// the viewer's own scrubber maximum.
//
// The page chrome (top bar, sidebar, playback controls) is hidden so the
// 1000x1000 capture contains only the replay map and its HUD chips.
//
// Environment:
//   PLAYWRIGHT_CORE  path to the playwright-core module (default: require)
//   CHROMIUM_PATH    full path to a Chromium executable (default: playwright's)
const fs = require('fs');
const path = require('path');

function loadPlaywright() {
  const candidates = [];
  if (process.env.PLAYWRIGHT_CORE) candidates.push(process.env.PLAYWRIGHT_CORE);
  candidates.push('playwright-core');
  candidates.push(path.join(__dirname, 'node_modules', 'playwright-core'));
  for (const c of candidates) {
    try {
      return require(c);
    } catch (_) {
      // try next
    }
  }
  throw new Error('playwright-core not found; set PLAYWRIGHT_CORE or run npm install playwright-core');
}

(async () => {
  const { chromium } = loadPlaywright();
  const [html, roundIdxS, startS, endS, fpsS, outDir, sizeS] = process.argv.slice(2);
  if (!html || !outDir) {
    console.error('usage: node capture_viewer.js <viewer.html> <roundIdx0> <startMs> <endMs> <fps> <outDir> [size]');
    process.exit(2);
  }
  const roundIdx = Number(roundIdxS);
  const startMs = Number(startS);
  const endMs = Number(endS);
  const fps = Number(fpsS);
  const size = Number(sizeS || 1000);
  fs.mkdirSync(outDir, { recursive: true });
  // Remove old frames so a shorter rerun can never leave stale tail frames.
  for (const name of fs.readdirSync(outDir)) {
    if (/^view_\d+\.png$/.test(name)) fs.unlinkSync(path.join(outDir, name));
  }
  const browser = await chromium.launch({
    executablePath: process.env.CHROMIUM_PATH || undefined,
    headless: true,
    args: ['--disable-gpu', '--allow-file-access-from-files'],
  });
  const page = await browser.newPage({ viewport: { width: size, height: size }, deviceScaleFactor: 1 });
  page.on('pageerror', (e) => console.log('PAGEERR', e.message));
  await page.goto('file:///' + path.resolve(html).replace(/\\/g, '/'));
  await page.addStyleTag({ content: `
    .app { grid-template-rows: 1fr !important; }
    .topbar, .sidebar, .controls { display: none !important; }
    .workspace { grid-template-columns: 1fr !important; }
    .stage-col { grid-template-rows: 1fr !important; }
  `});
  await page.waitForTimeout(900);
  await page.evaluate((idx) => {
    const s = document.getElementById('round-select');
    s.value = String(idx);
    s.dispatchEvent(new Event('change', { bubbles: true }));
  }, roundIdx);
  await page.waitForTimeout(300);
  const range = await page.evaluate(() => {
    const s = document.getElementById('timeline-scrubber');
    return { min: Number(s.min), max: Number(s.max) };
  });
  console.log('range', JSON.stringify(range));
  const s0 = Math.max(startMs, range.min);
  const s1 = Math.min(endMs, range.max);
  if (s0 !== startMs || s1 !== endMs) {
    console.log(`clamped to viewer range: ${startMs}..${endMs} -> ${s0}..${s1}`);
  }
  const step = 1000 / fps;
  const n = Math.round((s1 - s0) / step) + 1;
  const t0 = Date.now();
  for (let i = 0; i < n; i++) {
    const ms = s0 + i * step;
    await page.evaluate((v) => {
      const s = document.getElementById('timeline-scrubber');
      s.value = String(v);
      s.dispatchEvent(new Event('input', { bubbles: true }));
    }, ms);
    await page.screenshot({ path: path.join(outDir, `view_${String(i).padStart(5, '0')}.png`) });
    if (i % 200 === 0) console.log('frame', i, '/', n, 't=', ms, 'elapsed', ((Date.now() - t0) / 1000).toFixed(1) + 's');
  }
  fs.writeFileSync(path.join(outDir, 'capture.json'), JSON.stringify({ roundIdx, startMs: s0, endMs: s1, fps, frames: n, size }, null, 2));
  console.log('done', n, 'frames in', ((Date.now() - t0) / 1000).toFixed(1) + 's');
  await browser.close();
})().catch((e) => { console.error(e); process.exit(1); });
