// Mock of the controller API (PLAN.md "API contract") for building viz/ without Go or Docker.
// Run: node tests/mock/server.mjs   (VIZ_PORT, default 5107; MOCK_MONITOR_S, default 10)
import http from 'node:http';
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const ROOT = path.join(path.dirname(fileURLToPath(import.meta.url)), '..', '..', 'viz');
const PORT = Number(process.env.VIZ_PORT || 5107);
const MONITOR_S = Number(process.env.MOCK_MONITOR_S || 10);
const TOKEN = 'mock-token';
const DEF = { version: '1.0', message: 'Hello from version 1', health_status: 200, startup_delay_ms: 0, latency_ms: 20, error_rate: 0 };
const STAGE_MS = 1000;
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const now = () => new Date().toISOString();

let instances, activeId, standbyId, seq, busy, monitor, monitorTimer, lastStatus, logs;
const clients = new Set();

function startBlue() {
  instances = []; activeId = standbyId = null; seq = 1; busy = ''; monitor = 0; logs = [];
  clearInterval(monitorTimer);
  const i = mk('blue', 1, { ...DEF }); i.phase = 'active'; i.health = 'healthy'; i.traffic = true; activeId = i.instance_id;
  log('success', 'Initial Blue is live', i.instance_id); status('Initial Blue is live', 'success');
}
function mk(env, n, release) {
  const i = { instance_id: `inst-${env}-${String(n).padStart(3, '0')}`, environment: env, version: release.version, release, phase: 'provisioning',
    health: 'unknown', traffic: false, request_count: 0, docker_status: 'running', created_at: now() };
  instances.push(i); return i;
}
const get = (id) => instances.find((i) => i.instance_id === id);
const rm = (id) => { instances = instances.filter((i) => i.instance_id !== id); if (standbyId === id) standbyId = null; if (activeId === id) activeId = null; };

function ws(obj) {
  const p = Buffer.from(JSON.stringify(obj)); const n = p.length;
  const h = n < 126 ? Buffer.from([0x81, n]) : n < 65536 ? Buffer.from([0x81, 126, n >> 8, n & 255]) : Buffer.concat([Buffer.from([0x81, 127, 0, 0, 0, 0]), Buffer.from([n >>> 24, (n >> 16) & 255, (n >> 8) & 255, n & 255])]);
  const f = Buffer.concat([h, p]);
  for (const s of clients) s.destroyed ? clients.delete(s) : s.write(f);
}
const state = () => ({ instances, active_instance_id: activeId, standby_instance_id: standbyId, busy, deploy_busy: busy === 'deploy', rollback_busy: busy === 'rollback',
  rollback_available: !!standbyId && !busy, monitor_remaining: monitor, live_release: get(activeId)?.release ?? DEF, last_status: lastStatus, logs });
let pending = false;
function push() { if (pending) return; pending = true; setTimeout(() => { pending = false; ws({ type: 'state', state: state() }); }, 50); }
function log(level, message, instance_id = '') {
  const entry = { timestamp: now(), level, message, instance_id }; logs.push(entry); logs = logs.slice(-120); ws({ type: 'log', entry }); push();
}
function status(message, level) { lastStatus = { message, level }; push(); }
function stage(s, message, level = 'info') { ws({ type: 'stage', stage: s, message, level }); }

function validate(r) {
  const bad = (field, reason) => ({ field, reason });
  if (!r || typeof r !== 'object' || Array.isArray(r)) return bad('release', 'must be a JSON object');
  const known = Object.keys(DEF);
  for (const k of Object.keys(r)) if (!known.includes(k)) return bad(k, 'unknown field');
  const int = (k, lo, hi) => (typeof r[k] !== 'number' || !Number.isInteger(r[k]) ? bad(k, 'must be an integer') : r[k] < lo || r[k] > hi ? bad(k, `must be between ${lo} and ${hi}`) : null);
  if (typeof r.version !== 'string' || !r.version || r.version.length > 16) return bad('version', 'must be a non-empty string of at most 16 characters');
  if (typeof r.message !== 'string' || r.message.length > 200) return bad('message', 'must be a string of at most 200 characters');
  return int('health_status', 200, 599) || int('startup_delay_ms', 0, 20000) || int('latency_ms', 0, 5000)
    || (typeof r.error_rate !== 'number' || r.error_rate < 0 || r.error_rate > 1 ? bad('error_rate', 'must be a number between 0 and 1') : null);
}

function startMonitor() {
  clearInterval(monitorTimer); monitor = MONITOR_S; push();
  monitorTimer = setInterval(() => {
    monitor--; push();
    if (monitor > 0) return;
    clearInterval(monitorTimer);
    if (standbyId) { log('info', `Auto-terminating standby ${standbyId}`, standbyId); rm(standbyId); }
    push();
  }, 1000);
}

async function runDeploy(c) {
  const fail = (msg) => { c.phase = 'unhealthy'; stage('failed', msg, 'error'); status(msg, 'error'); log('error', msg, c.instance_id); rm(c.instance_id); busy = ''; push(); };
  stage('creating', `Creating ${c.instance_id}`); log('info', `Creating ${c.instance_id}`, c.instance_id);
  await sleep(STAGE_MS); stage('health', 'Running health checks');
  let ok = false;
  for (let n = 1; n <= 3 && !ok; n++) {
    const st = c.release.startup_delay_ms > (n - 1) * 3000 ? 503 : c.release.health_status;
    log(st === 200 ? 'info' : 'warn', `Health check ${n}/3 for ${c.instance_id}: ${st}`, c.instance_id);
    ok = st === 200; if (!ok && n < 3) await sleep(STAGE_MS);
  }
  if (!ok) return fail('Deployment failed: health checks did not pass');
  c.health = 'healthy'; stage('switching', 'Switching traffic'); await sleep(STAGE_MS);
  if (standbyId) { log('info', `Replacing standby ${standbyId}`, standbyId); rm(standbyId); }
  const old = get(activeId); old.phase = 'standby'; old.traffic = false; standbyId = old.instance_id;
  c.phase = 'active'; c.traffic = true; activeId = c.instance_id; seq++;
  log('success', `Traffic switched to ${c.instance_id}`, c.instance_id);
  stage('monitoring', 'Monitoring new version'); startMonitor(); await sleep(STAGE_MS);
  stage('completed', `Deployment completed: ${c.instance_id} is live`, 'success'); status(`Deployment completed: ${c.instance_id} is live`, 'success'); busy = ''; push();
}

async function api(req, res, url, body) {
  const send = (code, obj, h = {}) => { res.writeHead(code, { 'Content-Type': 'application/json', ...h }); res.end(obj === undefined ? '' : JSON.stringify(obj)); };
  const m = req.method, p = url.pathname;
  if (m === 'GET' && p === '/api/state') return send(200, state());
  if (m === 'GET' && p === '/api/default-release') return send(200, DEF);
  if (m === 'POST' && p === '/api/deploy') {
    if (busy) return send(409, { error: busy === 'deploy' ? 'Deployment already in progress' : 'Another operation is in progress' });
    const r = body?.release; stage('validating', 'Validating release'); const e = validate(r);
    if (e) { stage('failed', `Invalid release: ${e.field} ${e.reason}`, 'error'); return send(400, { error: `invalid release: ${e.field}: ${e.reason}`, ...e }); }
    busy = 'deploy'; const a = get(activeId);
    const c = mk(a?.environment === 'blue' ? 'green' : 'blue', seq + 1, r); push(); send(202, { instance_id: c.instance_id });
    return void runDeploy(c);
  }
  if (m === 'POST' && p === '/api/rollback') {
    if (busy) return send(409, { error: 'Another operation is in progress' });
    if (!standbyId) return send(409, { error: 'No standby to roll back to' });
    busy = 'rollback'; clearInterval(monitorTimer); monitor = 0; log('info', 'Rollback started'); push(); await sleep(400);
    const old = get(activeId), sb = get(standbyId); sb.phase = 'active'; sb.traffic = true; activeId = sb.instance_id; standbyId = null; rm(old.instance_id);
    log('success', 'Rollback completed', sb.instance_id); status(`Rolled back to ${sb.instance_id}`, 'success'); busy = ''; push();
    return send(200, { instance_id: sb.instance_id });
  }
  if (m === 'POST' && p === '/api/restart') {
    if (busy) return send(409, { error: 'Another operation is in progress' });
    startBlue(); push(); return send(200, { release: DEF });
  }
  if (m === 'POST' && p === '/api/terminate') {
    const i = get(body?.instance_id);
    if (!i) return send(404, { error: 'unknown instance' });
    if (busy) return send(409, { error: 'Another operation is in progress' });
    if (i.traffic && i.health === 'healthy') return send(409, { error: 'Cannot terminate the only healthy production instance' });
    if (standbyId === i.instance_id) { clearInterval(monitorTimer); monitor = 0; }
    log('info', `Terminated ${i.instance_id}`, i.instance_id); rm(i.instance_id); push(); return send(200, { instance_id: i.instance_id });
  }
  if (m === 'GET' && p === '/client/api/data') {
    const a = get(activeId), t0 = Date.now(); if (!a) return send(502, { error: 'nginx unreachable' });
    await sleep(a.release.latency_ms); const ms = Date.now() - t0; a.request_count++;
    const h = { 'X-Latency-Ms': String(ms) }, code = Math.random() < a.release.error_rate ? 500 : 200;
    log(code === 200 ? 'info' : 'error', `inst GET /api/data - ${code} (${ms}ms)`, a.instance_id);
    return send(code, code === 200 ? { message: a.release.message, version: a.release.version, environment: a.environment, instance_id: a.instance_id }
      : { error: 'simulated failure', instance_id: a.instance_id, environment: a.environment, version: a.version }, h);
  }
  if (m === 'POST' && p === '/internal/log') {
    if (req.headers['x-log-token'] !== TOKEN) return send(401, { error: 'invalid log token' });
    const i = get(body?.instance_id); if (i) i.request_count++;
    log('info', `inst ${body?.method} ${body?.path} - ${body?.status} (${body?.ms}ms)`, body?.instance_id || ''); return send(204);
  }
  return send(404, { error: 'not found' });
}

const MIME = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.woff2': 'font/woff2', '.json': 'application/json' };
const server = http.createServer((req, res) => {
  const url = new URL(req.url, 'http://x');
  if (/^\/(api|client|internal)\//.test(url.pathname)) {
    let raw = ''; req.on('data', (d) => (raw += d));
    return req.on('end', () => {
      let body; try { body = raw ? JSON.parse(raw) : undefined; } catch { res.writeHead(400, { 'Content-Type': 'application/json' }); return res.end('{"error":"bad json"}'); }
      api(req, res, url, body).catch((e) => { res.writeHead(500); res.end(String(e)); });
    });
  }
  let rel; try { rel = url.pathname === '/' ? 'index.html' : decodeURIComponent(url.pathname); } catch { res.writeHead(400); return res.end('bad request'); }
  const file = path.join(ROOT, rel);
  if (!(file === ROOT || file.startsWith(ROOT + path.sep)) || !fs.existsSync(file) || fs.statSync(file).isDirectory()) { res.writeHead(404); return res.end('not found'); }
  res.writeHead(200, { 'Content-Type': MIME[path.extname(file)] || 'application/octet-stream', 'Cache-Control': 'no-store' });
  fs.createReadStream(file).pipe(res);
});
server.on('upgrade', (req, sock) => {
  if (req.url !== '/ws') return sock.destroy();
  const accept = crypto.createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
  sock.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
  clients.add(sock);
  sock.on('data', (d) => { if ((d[0] & 15) === 8) { sock.end(Buffer.from([0x88, 0])); clients.delete(sock); } }); // close frame; other frames ignored
  sock.on('close', () => clients.delete(sock)); sock.on('error', () => clients.delete(sock));
  sock.write(Buffer.from([])); ws({ type: 'state', state: state() });
});
startBlue();
server.listen(PORT, '127.0.0.1', () => console.log(`mock on http://127.0.0.1:${PORT}`));
