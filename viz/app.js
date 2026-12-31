// Page logic for the blue-green lab. Talks only to its own origin; the contract is in PLAN.md "API contract".
'use strict';

const el = Object.fromEntries([...document.querySelectorAll('[id]')].map((node) => [node.id, node]));
const packet = document.querySelector('[data-testid="route-dot"]');
const calm = matchMedia('(prefers-reduced-motion: reduce)');
const STEPS = ['validating', 'creating', 'health', 'switching', 'monitoring', 'completed'];
const WAITING = 'Waiting for the controller…';
const HISTORY = 30;
const LOG_CAP = 120;

const view = { state: null, live: null, starting: null, entries: [], line: null, reported: '' };
const units = new Map(); // instance id -> { node, body, seen }
let editor;

// A tiny element builder: text goes in as text nodes, so nothing needs escaping.
function make(tag, props, ...children) {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children.filter((c) => c !== null && c !== undefined));
  return node;
}

const asJson = (value) => JSON.stringify(value, null, 2);

// Key order must not count as an edit.
const canonical = (value) => JSON.stringify(value, (key, v) =>
  v && typeof v === 'object' && !Array.isArray(v) ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, v[k]])) : v);

function draft() {
  try {
    const value = JSON.parse(editor.getValue());
    return value && typeof value === 'object' && !Array.isArray(value) ? value : null;
  } catch {
    return null;
  }
}

function clock(iso) {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  return [at.getHours(), at.getMinutes(), at.getSeconds()].map((part) => String(part).padStart(2, '0')).join(':');
}

function report(text, level) {
  el.outcome.textContent = text || '';
  el.outcome.classList.toggle('bad', level === 'error');
  el.outcome.classList.toggle('good', level === 'success');
}

async function call(path, payload, method) {
  const init = { method: method || (payload ? 'POST' : 'GET') };
  if (payload) {
    init.headers = { 'Content-Type': 'application/json' };
    init.body = JSON.stringify(payload);
  }
  const response = await fetch(path, init);
  const data = await response.json().catch(() => ({}));
  return { ok: response.ok, status: response.status, data };
}

// Asks in place, under the control that was pressed. Only one question is open at a time.
function ask(host, question, proceed) {
  for (const open of document.querySelectorAll('.ask')) open.remove();
  const box = make('div', { className: 'ask' });
  const choice = (label, className, testid, then) => {
    const button = make('button', { type: 'button', className, textContent: label });
    button.dataset.testid = testid;
    button.addEventListener('click', () => { box.remove(); then?.(); });
    return button;
  };
  box.append(
    make('span', { textContent: question }),
    choice('Confirm', 'act act-small act-warn', 'confirm-ok', proceed),
    choice('Cancel', 'act act-small', 'confirm-cancel'),
  );
  host.append(box);
}

// ----- deploy stages -----
let fadeTimer;
function showStage(stage, message) {
  const bar = el.stagebar;
  clearTimeout(fadeTimer);
  bar.hidden = false;
  bar.dataset.stage = stage;
  el.stageText.textContent = message || stage;
  el.track.classList.toggle('moving', stage === 'switching');
  const share = stage === 'failed' ? 1 : Math.max(0.06, STEPS.indexOf(stage) / (STEPS.length - 1));
  el.stageFill.style.width = `${share * 100}%`;
  if (stage === 'completed' || stage === 'failed') fadeTimer = setTimeout(hideStage, 2200);
}

function hideStage() {
  el.stagebar.hidden = true;
  delete el.stagebar.dataset.stage;
  el.stageFill.style.width = '0%';
}

// ----- which line carries traffic -----
let takeTimer;
function showLine(env) {
  // Flag a TAKE only on a change nginx has already made, never ahead of it.
  if (view.line && view.line !== env) {
    el.track.classList.add('taking');
    clearTimeout(takeTimer);
    takeTimer = setTimeout(() => el.track.classList.remove('taking'), 1200);
  }
  view.line = env;
  packet.dataset.env = env;
  el.linemap.dataset.live = env;
  for (const [colour, end, side] of [['blue', el.endBlue, el.sideBlue], ['green', el.endGreen, el.sideGreen]]) {
    const carrying = colour === env;
    end.classList.toggle('serving', carrying);
    side.classList.toggle('lit', carrying);
    side.querySelector('.side-role').textContent = carrying ? 'Program' : 'Preview';
  }
}

// ----- containers -----
const HEALTH_TONE = { healthy: 'is-good', unhealthy: 'is-bad' };
const PHASE_TONE = { provisioning: 'is-wait', active: 'is-good', unhealthy: 'is-bad', terminating: 'is-bad' };
const tag = (text, tone) => make('span', { className: `tag ${tone || ''}`, textContent: text });

function unitButton(kind, label, id, extra) {
  const button = make('button', { type: 'button', className: `act act-small ${extra}`, textContent: label });
  button.dataset.do = kind;
  button.dataset.testid = `${kind}-${id}`;
  return button;
}

function describe(box) {
  const id = box.instance_id;
  const end = unitButton('end', 'End', id, 'act-warn');
  end.disabled = box.traffic && box.health === 'healthy';
  return [
    make('div', { className: 'unit-head' },
      make('h3', { className: 'unit-name', textContent: id }),
      make('div', { className: 'unit-tags' },
        tag(box.environment, box.environment === 'blue' ? 'is-blue' : 'is-green'),
        tag(box.health, HEALTH_TONE[box.health] || 'is-wait'),
        tag(box.phase, PHASE_TONE[box.phase]),
        box.traffic ? tag('traffic', 'is-onair') : null)),
    make('div', { className: 'unit-foot' },
      make('p', {
        className: 'unit-facts',
        textContent: [`v${box.version}`, box.docker_status, `${Number(box.request_count) || 0} req`, clock(box.created_at)].join(' · '),
      }),
      make('div', { className: 'unit-acts' }, unitButton('logs', 'Logs', id, ''), end)),
  ];
}

function addUnit(box) {
  const id = box.instance_id;
  const body = make('div');
  const prompt = make('div');
  const node = make('section', { className: `unit line-${box.environment === 'green' ? 'green' : 'blue'}` }, body, prompt);
  node.dataset.testid = `card-${id}`;
  node.addEventListener('click', (event) => {
    const kind = event.target.closest('button[data-do]')?.dataset.do;
    if (kind === 'logs') {
      el.logSource.value = id;
      drawLog();
    } else if (kind === 'end') {
      ask(prompt, `End ${id}?`, () => act('/api/terminate', { instance_id: id }, 'Terminate failed'));
    }
  });
  el.fleet.append(node);
  const unit = { node, body, seen: '' };
  units.set(id, unit);
  return unit;
}

function retire(id, unit) {
  unit.node.classList.add('going');
  const drop = () => {
    unit.node.remove();
    if (units.get(id) === unit) units.delete(id);
  };
  if (calm.matches) drop(); else setTimeout(drop, 450);
}

// Units are kept by id so a fade can finish and an open question survives the next state push.
function drawFleet(boxes) {
  const present = new Set(boxes.map((box) => box.instance_id));
  for (const [id, unit] of units) {
    if (!present.has(id) && !unit.node.classList.contains('going')) retire(id, unit);
  }
  for (const box of boxes) {
    let unit = units.get(box.instance_id);
    if (!unit || unit.node.classList.contains('going')) unit = addUnit(box); // an id can return while its old row fades
    unit.node.classList.toggle('carrying', Boolean(box.traffic));
    const seen = JSON.stringify(box);
    if (seen !== unit.seen) {
      unit.seen = seen;
      unit.body.replaceChildren(...describe(box));
    }
  }
}

// ----- event log -----
function syncSources(boxes) {
  const ids = boxes.map((box) => box.instance_id);
  const signature = ids.join();
  const picker = el.logSource;
  if (picker.dataset.ids === signature) return;
  const chosen = picker.value;
  picker.dataset.ids = signature;
  picker.replaceChildren(new Option('Every instance', 'all'), ...ids.map((id) => new Option(id, id)));
  picker.value = ids.includes(chosen) ? chosen : 'all';
}

function logRow(entry) {
  const message = String(entry.message ?? '');
  const request = /^inst [A-Z]+ /.test(message);
  const level = ['warn', 'error', 'success'].includes(entry.level) ? entry.level : 'info';
  // Name the instance after the message, unless the message is a request or already says it.
  const source = entry.instance_id && !request && !message.includes(entry.instance_id)
    ? make('span', { className: 'entry-src', textContent: ` · ${entry.instance_id}` }) : null;
  return make('div', { className: `entry ${request && level === 'info' ? 'is-request' : `lv-${level}`}` },
    make('time', { textContent: `[${clock(entry.timestamp)}]` }),
    make('span', { className: 'entry-text' }, message, source));
}

function drawLog() {
  const chosen = el.logSource.value;
  const rows = view.entries.filter((e) => chosen === 'all' || e.instance_id === chosen).slice(-LOG_CAP);
  el.logFeed.replaceChildren(...rows.map(logRow));
  el.logFeed.scrollTop = el.logFeed.scrollHeight;
}

// ----- controller state -----
function markDirty() {
  const current = draft();
  el.dirtyFlag.hidden = Boolean(current && view.live && canonical(current) === canonical(view.live));
}

function render(state) {
  if (!state) return;
  const boxes = state.instances || [];
  view.state = state;
  view.live = state.live_release || view.live;
  drawFleet(boxes);

  el.doDeploy.disabled = el.doRestart.disabled = Boolean(state.busy);
  el.doRollback.disabled = Boolean(state.busy) || !state.rollback_available;

  const left = state.monitor_remaining || 0;
  el.countdown.hidden = left <= 0;
  el.countdownValue.textContent = `${left}s`;

  const latest = state.last_status;
  // Loaded or reconnected mid-deploy: no stage message yet, so the controller's status line fills the bar.
  if (state.deploy_busy && el.stagebar.hidden) showStage('in-progress', latest?.message);
  if (!state.deploy_busy) {
    el.track.classList.remove('moving'); // a lost stage message must not leave the pulse looping
    if (el.stagebar.dataset.stage === 'in-progress') hideStage();
  }
  const key = latest?.message ? `${latest.level}|${latest.message}` : '';
  if (key && key !== view.reported) {
    view.reported = key;
    report(latest.message, latest.level);
  }

  const serving = boxes.find((b) => b.instance_id === state.active_instance_id) || boxes.find((b) => b.traffic);
  if (serving) showLine(serving.environment);

  view.entries = state.logs || [];
  syncSources(boxes);
  drawLog();
  markDirty();
}

function listen() {
  const socket = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws`);
  window.__ws = socket; // tests/clickflow.mjs closes it to check the reconnect
  socket.addEventListener('message', ({ data }) => {
    const note = JSON.parse(data);
    if (note.type === 'state') render(note.state);
    if (note.type === 'stage') showStage(note.stage, note.message);
    if (note.type === 'log') {
      view.entries = [...view.entries, note.entry].slice(-LOG_CAP);
      drawLog();
    }
  });
  socket.addEventListener('close', () => setTimeout(listen, 1500));
}

// ----- release actions -----
async function act(path, payload, fallback) {
  const reply = await call(path, payload, 'POST');
  if (!reply.ok) report(reply.data.error || fallback, 'error');
  return reply;
}

async function deploy() {
  const release = draft();
  if (!release) return report('Release is not valid JSON', 'error');
  el.doDeploy.disabled = true;
  try {
    const reply = await act('/api/deploy', { release }, 'Deploy failed');
    if (reply.ok) report(`Deploying ${reply.data.instance_id}`);
    else el.doDeploy.disabled = Boolean(view.state?.busy);
  } catch (error) {
    report(String(error), 'error');
    el.doDeploy.disabled = false;
  }
}

function rollback() {
  const target = view.state?.standby_instance_id || 'the standby';
  ask(el.releaseAsk, `Roll traffic back to ${target}?`, () => act('/api/rollback', null, 'Rollback failed'));
}

function restart() {
  ask(el.releaseAsk, 'Restart everything? All instances are removed and Blue v1 starts again.', async () => {
    const reply = await act('/api/restart', null, 'Restart failed');
    if (reply.ok && reply.data.release) {
      view.starting = reply.data.release;
      editor.setValue(asJson(view.starting));
    }
  });
}

// A "try" button changes some fields and leaves the rest of the typed manifest alone.
function patch(fields) {
  const current = draft();
  if (!current) return report('Release is not valid JSON', 'error');
  editor.setValue(asJson({ ...current, ...fields }));
}

// ----- test client -----
function record(kind, title) {
  const hit = make('span', { className: 'hit newest', title });
  hit.dataset.env = kind;
  el.history.querySelector('.newest')?.classList.remove('newest');
  el.history.append(hit);
  while (el.history.children.length > HISTORY) el.history.firstElementChild.remove();
  const failed = el.history.querySelectorAll('[data-env="error"]').length;
  el.verdict.dataset.state = failed ? 'bad' : 'good';
  el.verdict.textContent = failed ? `${failed} failed of last ${el.history.children.length}` : 'Good service';
}

function linkState(text, tone) {
  el.link.textContent = text;
  el.link.className = `tag ${tone}`;
}

async function probe() {
  const began = performance.now();
  linkState('Requesting', 'is-wait');
  try {
    const response = await fetch('/client/api/data', { cache: 'no-store' });
    const took = Math.round(performance.now() - began);
    const raw = await response.text();
    let body;
    try { body = JSON.parse(raw); } catch { body = { raw }; }
    el.reply.textContent = asJson(body);
    el.gotCode.textContent = response.status;
    el.gotTime.textContent = `${response.headers.get('X-Latency-Ms') ?? took} ms`;
    el.gotInstance.textContent = body.instance_id || '—';
    el.gotVersion.textContent = body.version || '—';
    el.gotEnv.textContent = body.environment || '—';
    const served = response.ok && ['blue', 'green'].includes(body.environment);
    record(served ? body.environment : 'error', `${response.status} ${body.instance_id || ''}`);
    linkState(response.ok ? 'Connected' : 'Degraded', response.ok ? 'is-good' : 'is-bad');
  } catch (error) {
    record('error', String(error));
    linkState('Error', 'is-bad');
    el.reply.textContent = String(error);
  }
}

let repeat;
function setRepeat() {
  clearInterval(repeat);
  if (!el.fireAuto.checked) return;
  probe();
  repeat = setInterval(probe, 2500);
}

// ----- start -----
function offer(release) {
  if (view.starting || !release || !Object.keys(release).length) return;
  view.starting = release;
  editor.setValue(asJson(release));
}

// Retries until both the default release and a state are in; the socket may deliver the state first.
async function load() {
  for (;;) {
    try {
      if (!view.starting) {
        const reply = await call('/api/default-release');
        if (!reply.ok) throw new Error(`default-release ${reply.status}`);
        offer(reply.data);
      }
      if (!view.state) {
        const reply = await call('/api/state');
        if (!reply.ok) throw new Error(`state ${reply.status}`);
        render(reply.data);
      }
      if (el.outcome.textContent === WAITING) report('');
      return;
    } catch {
      report(WAITING, 'error');
      await new Promise((resume) => setTimeout(resume, 1500));
      offer(view.state?.live_release);
    }
  }
}

editor = CodeMirror.fromTextArea(el.manifest, {
  mode: { name: 'javascript', json: true },
  lineNumbers: true,
  lineWrapping: true,
  tabSize: 2,
  viewportMargin: Infinity,
});
window.__editor = editor; // tests/clickflow.mjs types through this
editor.on('change', markDirty);

el.doReset.addEventListener('click', () => editor.setValue(asJson(view.starting || {})));
el.doDeploy.addEventListener('click', deploy);
el.doRollback.addEventListener('click', rollback);
el.doRestart.addEventListener('click', restart);
el.tryGreeting.addEventListener('click', () => patch({ version: '2.0', message: 'Hello from version 2' }));
el.tryFailing.addEventListener('click', () => patch({ health_status: 500 }));
el.tryWarmup.addEventListener('click', () => patch({ startup_delay_ms: 8000 }));
el.tryErrors.addEventListener('click', () => patch({ error_rate: 0.2 }));
el.fireOnce.addEventListener('click', probe);
el.fireAuto.addEventListener('change', setRepeat);
el.logSource.addEventListener('change', drawLog);

listen();
load();
