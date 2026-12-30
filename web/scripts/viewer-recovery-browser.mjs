// Run from web/ with "node scripts/viewer-recovery-browser.mjs h265" (or h264).
// CHROMIUM selects the executable. Everything runs on loopback in a disposable
// profile, with a local canvas source, no KVM, HID device or credentials.
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { build } from 'vite';
import websocket from 'websocket';

const codec = process.argv[2];
if (!['h264', 'h265'].includes(codec)) throw Error('Specify h264 or h265');
const executable =
  process.env.CHROMIUM ??
  (process.platform === 'darwin'
    ? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
    : 'chromium');
const root = resolve(import.meta.dirname, '..');
const result = await build({
  root,
  configFile: false,
  logLevel: 'error',
  resolve: { alias: { '@': join(root, 'src') } },
  build: { write: false, rollupOptions: { input: join(root, 'scripts/viewer-recovery-page.mjs') } }
});

let input, signaling;
let rejectBothUntil = 0;
let rejectInputUntil = 0;
const silent = new Set();
const received = [];
const start = Date.now();
const log = (...args) => console.log(((Date.now() - start) / 1000).toFixed(2), ...args);
let finish, fail;
const promise = new Promise((resolve, reject) => {
  finish = resolve;
  fail = reject;
});
const server = createServer((request, response) => {
  if (request.url === '/app.js') {
    response.setHeader('Content-Type', 'text/javascript');
    return response.end(result.output[0].code);
  }
  if (request.method === 'GET') {
    response.setHeader('Content-Type', 'text/html');
    return response.end(
      '<!doctype html><video muted autoplay></video><script type="module" src="/app.js"></script>'
    );
  }
  if (request.headers.origin !== origin) return response.writeHead(403).end();
  response.end();
  log(request.url);
  switch (request.url) {
    case '/video':
      signaling.socket.destroy();
      break;
    case '/input':
      rejectInputUntil = Date.now() + 6000;
      input.socket.destroy();
      break;
    case '/both':
      rejectBothUntil = Date.now() + 17000;
      input.socket.destroy();
      signaling.socket.destroy();
      break;
    case '/silent':
      silent.add(input);
      silent.add(signaling);
      break;
    case '/pass':
      if (received.length === 1 && received[0] === 42) finish();
      else fail(Error('Expected only the fresh input marker'));
      break;
    case '/fail':
      fail(Error('Browser assertion failed'));
      break;
  }
});
const hub = new websocket.server({ httpServer: server, keepalive: false });
hub.on('request', (request) => {
  const path = request.resourceURL.pathname;
  const control = path === '/api/ws';
  if (request.origin !== origin || (!control && path !== '/api/stream/' + codec + '/webrtc'))
    return request.reject(403);
  if (Date.now() < rejectBothUntil || (control && Date.now() < rejectInputUntil))
    return request.reject(503);
  if (!control && signaling && request.resourceURL.query.resume !== '1') {
    fail(Error('Automatic video reconnect was not marked as passive'));
    return request.reject(400);
  }
  log('open', path);
  const socket = request.accept(null, request.origin);
  socket.on('error', (error) => log(error.message));
  if (control) input = socket;
  else {
    signaling = socket;
    socket.sendUTF(JSON.stringify({ event: 'video-status', data: '1' }));
  }
  socket.on('message', (message) => {
    if (silent.has(socket)) return;
    // Relay offers/candidates to the test peer in the page and answers back
    // to the production client. The same relay echoes signaling heartbeats.
    if (!control) socket.sendUTF(message.utf8Data);
    else if (message.binaryData[0] === 0)
      socket.sendUTF(JSON.stringify({ type: 'heartbeat', data: '' }));
    else if (message.binaryData[0] !== 5) received.push(message.binaryData[1]); // Viewer hello
  });
});
const profile = await mkdtemp(join(tmpdir(), 'nomad-viewer-'));
server.listen(0, '127.0.0.1');
await once(server, 'listening');
const origin = 'http://127.0.0.1:' + server.address().port;
const browser = spawn(
  executable,
  [
    '--headless=new',
    '--disable-background-networking',
    '--disable-sync',
    '--no-first-run',
    '--no-default-browser-check',
    '--enable-logging=stderr',
    '--user-data-dir=' + profile,
    origin + '/?' + codec
  ],
  { stdio: ['ignore', 'ignore', 'pipe'] }
);
browser.stderr.on('data', (data) => {
  for (const line of data.toString().split('\n'))
    if (line.includes('[probe]')) log(line.slice(line.indexOf('[probe]')));
});
browser.on('error', fail);
browser.once('exit', () => fail(Error('Chrome exited early')));
const timeout = setTimeout(() => fail(Error('Recovery timed out')), 125000);
try {
  await promise;
  log(codec, 'passed');
} finally {
  clearTimeout(timeout);
  hub.shutDown();
  server.closeAllConnections();
  server.close();
  if (browser.pid && browser.exitCode === null && browser.signalCode === null) {
    const closed = once(browser, 'exit');
    browser.kill();
    await closed;
  }
  // Chrome helpers can inherit the log pipe after the browser has exited.
  browser.stderr.destroy();
  await rm(profile, { recursive: true, force: true, maxRetries: 3 });
}
