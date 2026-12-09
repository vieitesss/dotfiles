#!/usr/bin/env node
// Measure one web screen: time to usable, alignment, text hierarchy, contrast,
// target size, and overflow. Prints JSON; with --out also writes a screenshot,
// an ARIA snapshot, and the JSON report.
import {spawn} from 'node:child_process';
import {statSync} from 'node:fs';
import {mkdir, mkdtemp, readFile, rm, writeFile} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';

const usage = 'Usage: layout.mjs <url> [--ready <css-selector>] [--mobile] [--out <dir>]';
const args = process.argv.slice(2);
const opts = {ready: 'body', mobile: false, out: null, url: null};
for (let i = 0; i < args.length; i++) {
  const a = args[i];
  if (a === '--ready') opts.ready = args[++i];
  else if (a === '--out') opts.out = args[++i];
  else if (a === '--mobile') opts.mobile = true;
  else if (a === '-h' || a === '--help') { console.log(usage); process.exit(0); }
  else if (!opts.url && !a.startsWith('--')) opts.url = a;
  else { console.error(usage); process.exit(2); }
}
if (!opts.url || !opts.ready) { console.error(usage); process.exit(2); }

const isFile = p => { try { return statSync(p).isFile(); } catch { return false; } };
const onPath = bin => (process.env.PATH || '').split(':').some(dir => isFile(join(dir, bin)));
// macOS installs browsers as app bundles, off PATH.
const macBrowsers = [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/Applications/Chromium.app/Contents/MacOS/Chromium',
];
const browser = process.env.USABILITY_BROWSER
  || ['chromium', 'chromium-browser', 'google-chrome'].find(onPath)
  || macBrowsers.find(isFile);
if (!browser) { console.error('No Chromium or Google Chrome on PATH or in /Applications; set USABILITY_BROWSER'); process.exit(2); }

const viewport = opts.mobile
  ? {width: 390, height: 780, deviceScaleFactor: 3, mobile: true}
  : {width: 1280, height: 800, deviceScaleFactor: 1, mobile: false};

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const profileDir = await mkdtemp(join(tmpdir(), 'usability-'));
const proc = spawn(browser, [
  '--headless', '--disable-gpu', '--disable-dev-shm-usage', '--no-first-run', ...(process.getuid?.() === 0 ? ['--no-sandbox'] : []),
  '--no-default-browser-check', '--disable-background-networking', '--disable-component-update',
  '--disable-sync', '--disable-extensions', '--password-store=basic', '--metrics-recording-only',
  `--window-size=${viewport.width},${viewport.height}`, `--user-data-dir=${profileDir}`,
  '--remote-debugging-address=127.0.0.1', '--remote-debugging-port=0', 'about:blank',
], {stdio: 'ignore'});

let socket;
async function cleanup() {
  try { socket?.close(); } catch {}
  if (proc.exitCode === null) {
    proc.kill('SIGTERM');
    for (let i = 0; i < 30 && proc.exitCode === null; i++) await sleep(100);
    if (proc.exitCode === null) proc.kill('SIGKILL');
  }
  await rm(profileDir, {recursive: true, force: true});
}

try {
  let wsUrl;
  for (let i = 0; i < 150 && !wsUrl; i++) {
    if (proc.exitCode !== null) throw new Error(`${browser} exited before CDP was ready`);
    try {
      const port = (await readFile(join(profileDir, 'DevToolsActivePort'), 'utf8')).split('\n')[0].trim();
      const pages = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
      wsUrl = pages.find(p => p.type === 'page' && p.webSocketDebuggerUrl)?.webSocketDebuggerUrl;
    } catch {}
    if (!wsUrl) await sleep(100);
  }
  if (!wsUrl) throw new Error('Timed out waiting for CDP');

  socket = new WebSocket(wsUrl);
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, {once: true});
    socket.addEventListener('error', reject, {once: true});
  });
  let seq = 0;
  const pending = new Map();
  socket.addEventListener('message', event => {
    const msg = JSON.parse(event.data);
    const req = msg.id && pending.get(msg.id);
    if (!req) return;
    pending.delete(msg.id);
    clearTimeout(req.timer);
    if (msg.error) req.reject(new Error(JSON.stringify(msg.error)));
    else req.resolve(msg.result);
  });
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++seq;
    const timer = setTimeout(() => { pending.delete(id); reject(new Error(`${method} timed out`)); }, 30000);
    pending.set(id, {resolve, reject, timer});
    socket.send(JSON.stringify({id, method, params}));
  });
  const evaluate = async expression => {
    const res = await send('Runtime.evaluate', {expression, returnByValue: true, awaitPromise: true});
    if (res.exceptionDetails) throw new Error(JSON.stringify(res.exceptionDetails));
    return res.result.value;
  };

  await send('Page.enable');
  await send('Emulation.setDeviceMetricsOverride', viewport);
  if (opts.mobile) {
    await send('Emulation.setTouchEmulationEnabled', {enabled: true});
    await send('Emulation.setCPUThrottlingRate', {rate: 4});
  }

  // Time to usable: navigation start until the ready element is visible,
  // enabled, and the topmost element at its centre (nothing covers it).
  const readyCheck = `(() => {
    const el = document.querySelector(${JSON.stringify(opts.ready)});
    if (!el) return false;
    const r = el.getBoundingClientRect();
    if (r.width < 1 || r.height < 1) return false;
    const cs = getComputedStyle(el);
    if (cs.visibility === 'hidden' || Number(cs.opacity) === 0 || el.disabled) return false;
    const top = document.elementFromPoint(r.left + r.width / 2, Math.min(r.top + r.height / 2, innerHeight - 1));
    return Boolean(top && (top === el || el.contains(top) || top.contains(el)));
  })()`;
  const t0 = Date.now();
  await send('Page.navigate', {url: opts.url});
  let timeToUsableMs = null;
  while (Date.now() - t0 < 20000) {
    try { if (await evaluate(readyCheck)) { timeToUsableMs = Date.now() - t0; break; } } catch {}
    await sleep(25);
  }
  // Let late layout settle before measuring geometry.
  await sleep(500);

  const report = await evaluate(`(async () => {
    const paint = Object.fromEntries(performance.getEntriesByType('paint').map(e => [e.name, Math.round(e.startTime)]));
    const lcp = await new Promise(resolve => {
      let last = null;
      try {
        new PerformanceObserver(l => { for (const e of l.getEntries()) last = e; })
          .observe({type: 'largest-contentful-paint', buffered: true});
      } catch {}
      setTimeout(() => resolve(last ? Math.round(last.startTime) : null), 100);
    });

    const visible = el => {
      const r = el.getBoundingClientRect();
      if (r.width < 1 || r.height < 1) return false;
      const cs = getComputedStyle(el);
      return cs.visibility !== 'hidden' && cs.display !== 'none' && Number(cs.opacity) > 0;
    };
    const path = el => {
      const parts = [];
      for (let n = el; n && n.nodeType === 1 && parts.length < 4; n = n.parentElement) {
        let s = n.localName;
        if (n.id) { parts.unshift(s + '#' + n.id); break; }
        const cls = [...n.classList].slice(0, 2).join('.');
        if (cls) s += '.' + cls;
        const sib = n.parentElement ? [...n.parentElement.children].filter(c => c.localName === n.localName) : [];
        if (sib.length > 1) s += ':nth-of-type(' + (sib.indexOf(n) + 1) + ')';
        parts.unshift(s);
      }
      return parts.join(' > ');
    };
    const ownText = el => [...el.childNodes].filter(n => n.nodeType === 3).map(n => n.textContent).join(' ').replace(/\\s+/g, ' ').trim();
    const sample = s => s.length > 40 ? s.slice(0, 37) + '...' : s;
    const r1 = n => Math.round(n * 10) / 10;

    const all = [...document.body.querySelectorAll('*')].filter(el =>
      !['script', 'style', 'noscript', 'template', 'br'].includes(el.localName) && visible(el));

    // Sibling alignment: in a stacked group, each item should share a left
    // edge, centre, or right edge; in a row, a top, centre, or bottom.
    const misaligned = [];
    const parents = new Set(all.map(el => el.parentElement).filter(Boolean));
    for (const p of parents) {
      const kids = [...p.children].filter(c => all.includes(c) && getComputedStyle(c).position !== 'absolute' && getComputedStyle(c).position !== 'fixed');
      if (kids.length < 2) continue;
      const rects = kids.map(k => k.getBoundingClientRect());
      const stacked = rects.every((r, i) => i === 0 || r.top >= rects[i - 1].bottom - 2);
      const row = rects.every((r, i) => i === 0 || r.left >= rects[i - 1].right - 2);
      if (!stacked && !row) continue;
      for (let i = 1; i < kids.length; i++) {
        const a = rects[i - 1], b = rects[i];
        const d = stacked
          ? [Math.abs(a.left - b.left), Math.abs((a.left + a.right) / 2 - (b.left + b.right) / 2), Math.abs(a.right - b.right)]
          : [Math.abs(a.top - b.top), Math.abs((a.top + a.bottom) / 2 - (b.top + b.bottom) / 2), Math.abs(a.bottom - b.bottom)];
        const off = Math.min(...d);
        if (off > 0.5 && off <= 4) misaligned.push({kind: stacked ? 'stacked' : 'row', offsetPx: r1(off), a: path(kids[i - 1]), b: path(kids[i])});
      }
    }

    // Text edges: neighbouring left-aligned text blocks whose first glyphs
    // start 1-4 px apart read as a mistake, even across different parents.
    const textBlocks = [];
    for (const el of all) {
      const t = ownText(el);
      if (!t) continue;
      const cs = getComputedStyle(el);
      if (cs.textAlign === 'center' || cs.textAlign === 'right' || cs.display === 'inline') continue;
      const node = [...el.childNodes].find(n => n.nodeType === 3 && n.textContent.trim());
      const range = document.createRange();
      range.selectNodeContents(node);
      const rr = range.getClientRects()[0];
      if (rr) textBlocks.push({el, left: rr.left, top: rr.top, bottom: rr.bottom, text: t});
    }
    textBlocks.sort((a, b) => a.top - b.top);
    const textEdges = [];
    for (let i = 1; i < textBlocks.length; i++) {
      const b = textBlocks[i];
      for (let j = i - 1; j >= 0; j--) {
        const a = textBlocks[j];
        if (b.top - a.bottom > 48) break;
        const off = Math.abs(a.left - b.left);
        if (off > 0.5 && off <= 4) { textEdges.push({offsetPx: r1(off), a: sample(a.text), b: sample(b.text), aPath: path(a.el), bPath: path(b.el)}); break; }
        if (off <= 0.5) break;
      }
    }

    // Colour helpers.
    const parse = c => { const m = c.match(/rgba?\\(([^)]+)\\)/); if (!m) return null; const v = m[1].split(/[ ,\\/]+/).filter(Boolean).map(Number); return {r: v[0], g: v[1], b: v[2], a: v[3] ?? 1}; };
    const lum = ({r, g, b}) => { const f = x => { x /= 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; }; return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(b); };
    const ratio = (x, y) => { const [h, l] = [lum(x), lum(y)].sort((p, q) => q - p); return (h + 0.05) / (l + 0.05); };
    const blend = (fg, bg) => ({r: fg.r * fg.a + bg.r * (1 - fg.a), g: fg.g * fg.a + bg.g * (1 - fg.a), b: fg.b * fg.a + bg.b * (1 - fg.a), a: 1});
    const background = el => {
      const layers = [];
      for (let n = el; n; n = n.parentElement) {
        const cs = getComputedStyle(n);
        if (cs.backgroundImage !== 'none') return null;
        const c = parse(cs.backgroundColor);
        if (c && c.a > 0) { layers.push(c); if (c.a >= 1) break; }
      }
      let bg = {r: 255, g: 255, b: 255, a: 1};
      for (const c of layers.reverse()) bg = blend(c, bg);
      return bg;
    };

    // Text styles: hierarchy levels, near-duplicates, and contrast.
    const styles = new Map();
    const lowContrast = [];
    for (const {el, text} of textBlocks.concat(all.filter(el => getComputedStyle(el).display === 'inline' && ownText(el)).map(el => ({el, text: ownText(el)})))) {
      const cs = getComputedStyle(el);
      const size = parseFloat(cs.fontSize), weight = Number(cs.fontWeight) || 400;
      const fg = parse(cs.color);
      const key = size + 'px/' + weight + '/' + cs.color;
      const s = styles.get(key) || {size, weight, color: cs.color, family: cs.fontFamily.split(',')[0], chars: 0, sample: sample(text)};
      s.chars += text.length;
      styles.set(key, s);
      const bg = background(el);
      if (fg && bg) {
        const cr = ratio(blend(fg, bg), bg);
        const large = size >= 24 || (size >= 18.66 && weight >= 700);
        const min = large ? 3 : 4.5;
        if (cr < min) lowContrast.push({ratio: r1(cr), min, sizePx: size, weight, text: sample(text), path: path(el)});
      }
    }
    const textStyles = [...styles.values()].sort((a, b) => b.size - a.size || b.weight - a.weight);
    const nearDuplicateStyles = [];
    for (let i = 0; i < textStyles.length; i++) for (let j = i + 1; j < textStyles.length; j++) {
      const a = textStyles[i], b = textStyles[j];
      const ca = parse(a.color), cb = parse(b.color);
      const sameColorish = ca && cb && ratio(ca, cb) < 1.3;
      const sizeClose = Math.abs(a.size - b.size) < 2;
      const weightClose = Math.abs(a.weight - b.weight) < 200;
      if (sizeClose && weightClose && sameColorish) nearDuplicateStyles.push({a: a.size + 'px/' + a.weight + ' ' + a.color + ' "' + a.sample + '"', b: b.size + 'px/' + b.weight + ' ' + b.color + ' "' + b.sample + '"'});
    }

    // Targets under 24x24 CSS px, excluding links inside running text.
    const interactive = all.filter(el => el.matches('a[href], button, input:not([type=hidden]), select, textarea, summary, [role=button], [role=link], [role=tab], [role=menuitem], [tabindex]:not([tabindex="-1"])'));
    const smallTargets = interactive.filter(el => {
      const r = el.getBoundingClientRect();
      if (r.width >= 24 && r.height >= 24) return false;
      if (el.localName === 'a' && getComputedStyle(el).display === 'inline' && ownText(el.parentElement)) return false;
      return true;
    }).map(el => {
      const r = el.getBoundingClientRect();
      // WCAG 2.5.8 spacing exception: a 24px circle centred on the target
      // touches no other target.
      const cx = (r.left + r.right) / 2, cy = (r.top + r.bottom) / 2;
      const spacingOk = !interactive.some(o => {
        if (o === el || o.contains(el) || el.contains(o)) return false;
        const q = o.getBoundingClientRect();
        const dx = Math.max(q.left - cx, 0, cx - q.right), dy = Math.max(q.top - cy, 0, cy - q.bottom);
        return dx * dx + dy * dy < 144;
      });
      return {w: r1(r.width), h: r1(r.height), spacingOk, label: sample(el.getAttribute('aria-label') || el.textContent.trim() || el.localName), path: path(el)};
    });

    const doc = document.scrollingElement;
    const overflowing = all.filter(el => el.getBoundingClientRect().right > innerWidth + 1).slice(0, 10).map(path);
    const clipped = all.filter(el => {
      const cs = getComputedStyle(el);
      return ['hidden', 'clip'].includes(cs.overflowX) && el.scrollWidth > el.clientWidth + 1 && ownText(el);
    }).slice(0, 20).map(el => ({text: sample(el.textContent.trim()), ellipsis: getComputedStyle(el).textOverflow === 'ellipsis', path: path(el)}));

    return {
      paint, lcpMs: lcp,
      horizontalOverflow: doc.scrollWidth > doc.clientWidth + 1 ? {scrollWidth: doc.scrollWidth, clientWidth: doc.clientWidth, elements: overflowing} : null,
      misaligned, textEdges, textStyles, nearDuplicateStyles, lowContrast, smallTargets, clipped,
    };
  })()`);

  const result = {
    url: opts.url, viewport: opts.mobile ? 'mobile 390x780, 4x CPU' : 'desktop 1280x800',
    ready: opts.ready, timeToUsableMs, ...report,
  };

  if (opts.out) {
    await mkdir(opts.out, {recursive: true});
    const shot = await send('Page.captureScreenshot', {format: 'png'});
    await writeFile(join(opts.out, 'screen.png'), Buffer.from(shot.data, 'base64'));
    const {nodes} = await send('Accessibility.getFullAXTree');
    const byId = new Map(nodes.map(n => [n.nodeId, n]));
    const lines = [];
    const walk = (n, depth) => {
      const role = n.role?.value, name = n.name?.value;
      const show = !n.ignored && role && !['generic', 'none', 'InlineTextBox', 'StaticText', 'LineBreak'].includes(role);
      if (show) lines.push('  '.repeat(depth) + '- ' + role + (name ? ' "' + name + '"' : ''));
      for (const id of n.childIds || []) { const c = byId.get(id); if (c) walk(c, show ? depth + 1 : depth); }
    };
    if (nodes[0]) walk(nodes[0], 0);
    await writeFile(join(opts.out, 'aria.txt'), lines.join('\n') + '\n');
    await writeFile(join(opts.out, 'layout.json'), JSON.stringify(result, null, 2) + '\n');
    result.evidence = {screenshot: join(opts.out, 'screen.png'), aria: join(opts.out, 'aria.txt'), json: join(opts.out, 'layout.json')};
  }
  console.log(JSON.stringify(result, null, 2));
  if (timeToUsableMs === null) process.exitCode = 1;
} finally {
  await cleanup();
}
