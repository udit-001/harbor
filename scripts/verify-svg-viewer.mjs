#!/usr/bin/env node
// End-to-end check of the svg page viewer inside the real pageview shell.
// Drives a headless Chrome over CDP with real mouse input against a real
// harbor server, so it exercises what a user does: drag-to-pan on a shape,
// plain-click a shape, and fit a drawing that has no viewBox.
//
// Usage: node scripts/verify-svg-viewer.mjs   (needs `go`, `google-chrome`, a free port)
// Exit 0 when every check passes; prints each check's observed values.
import { spawn, execFileSync } from 'node:child_process';
import { mkdtempSync, mkdirSync, writeFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const PORT = 9123, CHROME_PORT = 9333;
const root = new URL('..', import.meta.url).pathname;
const tmp = mkdtempSync(join(tmpdir(), 'harbor-svgview-'));
const env = { ...process.env, HOME: tmp, XDG_CONFIG_HOME: join(tmp, 'cfg') };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const results = {};
let server, chrome;

try {
  mkdirSync(env.XDG_CONFIG_HOME, { recursive: true });
  execFileSync('go', ['build', '-o', 'bin/harbor', './cmd/harbor'], { cwd: root });
  const harbor = (...args) => execFileSync(join(root, 'bin/harbor'), args, { cwd: root, env }).toString();

  const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="800" height="600">' +
    '<rect width="800" height="600" fill="#fff"/><rect id="big" x="100" y="100" width="480" height="360" fill="#8fbcbb"/>' +
    '<circle id="dot" cx="700" cy="520" r="40" fill="red"/></svg>';
  const src = join(tmp, 'drag.svg');
  writeFileSync(src, svg);
  harbor('workspace', 'create', 'verify', '--dir', join(tmp, 'ws'));
  harbor('page', 'add', src, '--workspace', 'verify', '--title', 'Drag');

  server = spawn(join(root, 'bin/harbor'), ['start', '--foreground', '--no-open', '--port', String(PORT)], { cwd: root, env, stdio: 'ignore' });
  chrome = spawn('google-chrome', ['--headless=new', '--no-sandbox', `--remote-debugging-port=${CHROME_PORT}`, '--window-size=700,500', `--user-data-dir=${join(tmp, 'chrome')}`, 'about:blank'], { stdio: 'ignore' });
  for (const url of [`http://127.0.0.1:${PORT}/page/drag`, `http://127.0.0.1:${CHROME_PORT}/json/version`]) {
    for (let i = 0; ; i++) { try { if ((await fetch(url)).ok) break; } catch { /* not up yet */ } if (i > 50) throw new Error(`not reachable: ${url}`); await sleep(200); }
  }

  const tab = await (await fetch(`http://127.0.0.1:${CHROME_PORT}/json/new?about:blank`, { method: 'PUT' })).json();
  const ws = new WebSocket(tab.webSocketDebuggerUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej; });
  let id = 0; const pending = new Map();
  ws.onmessage = (e) => { const m = JSON.parse(e.data); if (m.id && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); } };
  const send = (method, params = {}) => new Promise((res) => { const i = ++id; pending.set(i, res); ws.send(JSON.stringify({ id: i, method, params })); });
  const evalJS = async (expr) => {
    const r = await send('Runtime.evaluate', { expression: expr, returnByValue: true });
    if (r.result.exceptionDetails) throw new Error(JSON.stringify(r.result.exceptionDetails));
    return r.result.result.value;
  };
  const mouse = (type, x, y) => send('Input.dispatchMouseEvent', { type, x, y, button: 'left', buttons: type === 'mouseReleased' ? 0 : 1, clickCount: 1 });

  await send('Page.enable');
  await send('Page.navigate', { url: `http://127.0.0.1:${PORT}/page/drag` });
  await sleep(1200);

  // The reader-mode comment pill, by the inline style the shell gives it.
  const pill = `(() => { const p = document.querySelector('div[role="group"][style*="999999"]'); return p ? p.style.opacity : null; })()`;
  const shape = await evalJS(`(() => { const f = document.getElementById('frame'), fr = f.getBoundingClientRect();
    const r = f.contentDocument.getElementById('big').getBoundingClientRect();
    return { x: fr.left + r.left, y: fr.top + r.top, w: r.width, h: r.height }; })()`);

  // Drag-to-pan that presses and releases on the same shape must not raise the pill.
  const x0 = shape.x + 30, y0 = shape.y + 30, x1 = shape.x + shape.w - 30, y1 = shape.y + shape.h - 30;
  await mouse('mouseMoved', x0, y0); await mouse('mousePressed', x0, y0);
  for (let i = 1; i <= 10; i++) await mouse('mouseMoved', x0 + (x1 - x0) * i / 10, y0 + (y1 - y0) * i / 10);
  await mouse('mouseReleased', x1, y1); await sleep(150);
  const afterDrag = await evalJS(pill);
  results.dragPanDoesNotPick = { pill: afterDrag, pass: afterDrag === null };

  // A plain click on the shape must raise the pill.
  const cx = shape.x + shape.w / 2, cy = shape.y + shape.h / 2;
  await mouse('mouseMoved', cx, cy); await mouse('mousePressed', cx, cy); await mouse('mouseReleased', cx, cy); await sleep(150);
  const afterClick = await evalJS(pill);
  results.plainClickPicks = { pill: afterClick, pass: afterClick === '1' };

  // A drawing without a viewBox scales: the red dot shrinks with the svg box and stays inside it.
  const geo = await evalJS(`(() => { const d = document.getElementById('frame').contentDocument, svg = d.querySelector('#board svg');
    const s = svg.getBoundingClientRect(), r = d.getElementById('dot').getBoundingClientRect();
    return { viewBox: svg.getAttribute('viewBox'), label: d.getElementById('zVal').textContent, svgW: s.width, dot: [r.left - s.left, r.width] }; })()`);
  const k = geo.svgW / 800;
  results.noViewBoxScales = { ...geo, pass: geo.viewBox === '0 0 800 600' && Math.abs(geo.dot[1] - 80 * k) < 1 && geo.dot[0] + geo.dot[1] <= geo.svgW + 1 };
  ws.close();
} finally {
  // Chrome may be a wrapper that launches the real browser out of this process
  // tree, so ask the browser itself to exit over its debugging socket.
  try {
    const { webSocketDebuggerUrl } = await (await fetch(`http://127.0.0.1:${CHROME_PORT}/json/version`)).json();
    const b = new WebSocket(webSocketDebuggerUrl);
    await new Promise((res, rej) => { b.onopen = () => b.send(JSON.stringify({ id: 1, method: 'Browser.close' })); b.onerror = rej; b.onmessage = res; b.onclose = res; setTimeout(res, 2000); });
    b.close();
  } catch { /* browser never came up */ }
  if (server?.pid) server.kill();
  await sleep(500);
  rmSync(tmp, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}

console.log(JSON.stringify(results, null, 1));
const failed = Object.entries(results).filter(([, v]) => !v.pass).map(([k]) => k);
console.log(failed.length ? `FAIL: ${failed.join(', ')}` : 'PASS: all');
process.exit(failed.length ? 1 : 0);
