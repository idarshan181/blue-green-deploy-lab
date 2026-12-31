// Drives the brief's click flow 1-7 in headless Chromium at 1280x800 and 390x844.
// Usage: node tests/clickflow.mjs [baseUrl]   (default http://127.0.0.1:5107)
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const PW = process.env.PLAYWRIGHT_PATH || 'playwright';
let chromium;
try { ({ chromium } = await import(PW)); } catch { console.error(`Playwright not found at ${PW}; set PLAYWRIGHT_PATH`); process.exit(2); }

const BASE = (process.argv[2] || 'http://127.0.0.1:5107').replace(/\/$/, '');
const SHOTS = process.env.SHOTS_DIR || path.join(os.tmpdir(), 'bg-shots');
fs.mkdirSync(SHOTS, { recursive: true });
const T = (id) => `[data-testid="${id}"]`;
const LONG = Number(process.env.LONG_MS) || 90000; // real stack: health ~6 s, monitor 30 s
let failures = 0;

async function runViewport(browser, w, h) {
  const tag = `${w}x${h}`;
  const page = await (await browser.newContext({ viewport: { width: w, height: h } })).newPage();
  const problems = [];
  page.on('console', (m) => m.type() === 'error' && problems.push(`console: ${m.text()}`));
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`));
  page.on('request', (r) => { const u = r.url(); if (!u.startsWith(BASE) && !/^(data|blob):/.test(u)) problems.push(`external request: ${u}`); });
  page.on('websocket', (s) => { if (!s.url().startsWith(BASE.replace('http', 'ws'))) problems.push(`external ws: ${s.url()}`); });

  const shot = (n) => page.screenshot({ path: `${SHOTS}/${tag}-${n}.png`, fullPage: true });
  const step = async (name, fn) => { try { await fn(); console.log(`  ok   ${tag} ${name}`); } catch (e) { failures++; console.log(`  FAIL ${tag} ${name}: ${e.message.split('\n')[0]}`); e.reported = true; await shot(`FAIL-${name.replace(/\W+/g, '-')}`); throw e; } };
  const ok = (c, m) => { if (!c) throw new Error(m); };
  const cardIds = () => page.$$eval('[data-testid^="card-"]:not(.going)', (n) => n.map((e) => e.dataset.testid ?? e.getAttribute('data-testid')).sort());
  const squares = () => page.$$eval(`${T('squares')} .hit`, (n) => n.map((e) => e.dataset.env));
  const dotEnv = () => page.getAttribute(T('route-dot'), 'data-env');
  const noErrorSquares = async (when) => ok(!(await squares()).includes('error'), `red square ${when}: ${await squares()}`);
  const activeCard = () => page.evaluate(() => { const c = [...document.querySelectorAll('[data-testid^="card-"]:not(.going)')].find((e) => e.textContent.includes('traffic')); return c ? c.getAttribute('data-testid') : null; });
  const GREEN = 'rgb(22, 131, 74)', RED = 'rgb(198, 47, 38)';
  const fillIs = (rgb) => page.waitForFunction((c) => getComputedStyle(document.getElementById('stageFill')).backgroundColor === c, rgb, { timeout: LONG });
  // a card must get .going (fade-out) before it detaches
  const clearLeft = () => page.evaluate(() => window.__left.clear());
  const didLeave = async (testid) => ok(await page.evaluate((t) => window.__left.has(t), testid), `${testid} detached without .going`);
  const lastSquare = (env) => page.waitForFunction((e) => { const s = document.querySelectorAll('[data-testid="squares"] .hit'); return s.length && s[s.length - 1].dataset.env === e; }, env, { timeout: 15000 });
  const setRelease = (patch) => page.evaluate((p) => window.__editor.setValue(JSON.stringify({ version: '1.0', message: 'Hello from version 1', health_status: 200, startup_delay_ms: 0, latency_ms: 20, error_rate: 0, ...p }, null, 2)), patch);
  // deploy a healthy v2, wait for traffic flip; returns { id, env }
  async function deployGood() {
    const before = await dotEnv(); const want = before === 'blue' ? 'green' : 'blue';
    await setRelease({ version: '2.0', message: 'Hello from version 2' });
    await page.waitForSelector(`${T('deploy')}:enabled`, { timeout: LONG });
    const [resp] = await Promise.all([page.waitForResponse((r) => r.url().endsWith('/api/deploy')), page.click(T('deploy'))]);
    const id = (await resp.json()).instance_id;
    await page.waitForSelector(T(`card-${id}`));
    await page.waitForSelector(`${T('route-dot')}[data-env="${want}"]`, { timeout: LONG });
    await page.waitForSelector(`${T('deploy')}:enabled`, { timeout: LONG });
    return { id, env: want };
  }

  try {
    await page.goto(BASE);
    await page.waitForSelector('[data-testid^="card-"]');
    await page.evaluate(() => {
      window.__left = new Set();
      new MutationObserver((recs) => recs.forEach((r) => r.target.classList && r.target.classList.contains('going') && window.__left.add(r.target.getAttribute('data-testid'))))
        .observe(document.body, { subtree: true, attributes: true, attributeFilter: ['class'] });
    });
    // clean slate through the UI (also exercises inline confirm)
    await page.waitForSelector(`${T('restart')}:enabled`, { timeout: LONG });
    await page.click(T('restart'));
    // Restart answers only once the new Blue is live; waiting on it avoids racing a Blue card left from the last run.
    await Promise.all([page.waitForResponse((r) => r.url().endsWith('/api/restart'), { timeout: LONG }), page.click(T('confirm-ok'))]);
    await page.waitForFunction(() => document.querySelectorAll('[data-testid^="card-"]:not(.going)').length === 1, null, { timeout: LONG });
    await page.waitForSelector(T('card-inst-blue-001'));
    // Restart holds the operation lock until Blue is live, so Deploy re-enables only then.
    await page.waitForSelector(`${T('deploy')}:enabled`, { timeout: LONG });

    await step('1 load: default release, Blue card, dot on Blue', async () => {
      await page.waitForSelector(`${T('editor')} .CodeMirror`);
      ok((await page.evaluate(() => window.__editor.getValue())).includes('Hello from version 1'), 'default release missing');
      ok((await dotEnv()) === 'blue', 'dot not on blue');
      ok(await page.isHidden(T('unsaved')), 'unsaved shown on load');
      ok(await page.isVisible(T('card-inst-blue-001')), 'blue card missing');
      await page.check(T('auto'));
      await page.waitForFunction(() => document.querySelectorAll('[data-testid="squares"] .hit').length >= 2, null, { timeout: 15000 });
      ok((await squares()).every((e) => e === 'blue'), 'squares not all blue');
      ok((await page.textContent(T('conn'))) === 'Connected', 'conn badge not Connected');
      if (w <= 600) {
        const tops = await page.evaluate(() => ['probe', 'release', 'fleet', 'log'].map((a) => document.querySelector(`.zone-${a}`).getBoundingClientRect().top));
        ok(tops.every((t, i) => i === 0 || t > tops[i - 1]), `mobile panel order wrong: ${tops}`);
      }
      await shot('1-load');
    });

    await step('2 edit shows Unsaved', async () => {
      await page.click(T('preset-v2'));
      await page.waitForSelector(T('unsaved'), { state: 'visible' });
      ok(JSON.parse(await page.evaluate(() => window.__editor.getValue())).version === '2.0', 'preset did not edit');
    });

    let green;
    await step('3 deploy: bar, green card, dot slides, green squares, monitor', async () => {
      const [resp] = await Promise.all([page.waitForResponse((r) => r.url().endsWith('/api/deploy')), page.click(T('deploy'))]);
      green = (await resp.json()).instance_id;
      ok(green === 'inst-green-002', `candidate id ${green}`);
      await fillIs(GREEN); // bar is green at completed (it hides 2.2 s later, so watch it first)
      await page.waitForSelector(T('card-inst-green-002'));
      ok(/provisioning|active/.test(await page.textContent(T('card-inst-green-002'))), 'green card shows no phase');
      await page.waitForFunction(() => (document.querySelector('[data-testid="card-inst-green-002"]') || { textContent: '' }).textContent.includes('active'), null, { timeout: LONG });
      await page.waitForSelector(`${T('progress')}:not([hidden])`);
      await page.waitForSelector(`${T('route-dot')}[data-env="green"]`, { timeout: LONG });
      await shot('3-deploying');
      await lastSquare('green');
      await page.waitForSelector(T('monitor'), { state: 'visible', timeout: 15000 });
      await page.waitForSelector(T('unsaved'), { state: 'hidden' });
      ok((await page.textContent(`${T('card-inst-blue-001')}`)).includes('standby'), 'blue not standby');
      await noErrorSquares('after deploy');
      const small = await page.evaluate(() => [...document.body.querySelectorAll('*')].filter((e) => [...e.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim()) && e.getClientRects().length && getComputedStyle(e).visibility !== 'hidden' && parseFloat(getComputedStyle(e).fontSize) < 14).map((e) => e.tagName + '.' + e.className));
      ok(!small.length, `text under 14px: ${small}`);
      const keys = await page.evaluate(() => ['#countdownValue', '.readout-big dd'].flatMap((q) => [...document.querySelectorAll(q)]).map((e) => parseFloat(getComputedStyle(e).fontSize)));
      ok(keys.length === 3 && keys.every((f) => f >= 28), `key numbers under 28px: ${keys}`);
      await shot('3-deployed');
    });

    await step('4 broken health: 3 attempts, red bar, candidate gone, dot stays', async () => {
      const before = await cardIds();
      await page.click(T('preset-broken'));
      await page.waitForSelector(`${T('deploy')}:enabled`, { timeout: LONG });
      const dotBefore = await dotEnv();
      await page.evaluate(() => {
        const d = document.querySelector('[data-testid="route-dot"]'); window.__dotSeen = new Set([d.dataset.env]);
        new MutationObserver(() => window.__dotSeen.add(d.dataset.env)).observe(d, { attributes: true, attributeFilter: ['data-env'] });
      });
      await clearLeft();
      const [resp] = await Promise.all([page.waitForResponse((r) => r.url().endsWith('/api/deploy')), page.click(T('deploy'))]);
      const bad = (await resp.json()).instance_id;
      await page.waitForSelector(`${T('progress')}[data-stage="failed"]`, { timeout: LONG });
      await fillIs(RED);
      await page.waitForSelector(T(`card-${bad}`), { state: 'detached', timeout: 15000 });
      await didLeave(`card-${bad}`);
      const logs = await page.textContent(T('logs'));
      for (const n of [1, 2, 3]) ok(logs.includes(`Health check ${n}/3 for ${bad}`), `missing Health check ${n}/3 for ${bad}`);
      ok((await page.textContent(T('progress'))).includes('Deployment failed'), 'failed label missing');
      ok((await page.getAttribute(T('status'), 'class')).includes('bad'), 'status not red');
      const seen = await page.evaluate(() => [...window.__dotSeen]);
      ok(dotBefore === 'green' && seen.length === 1 && seen[0] === 'green' && (await dotEnv()) === 'green', `dot moved: ${seen}`);
      ok(JSON.stringify(await cardIds()) === JSON.stringify(before), 'cards changed');
      await shot('4-failed');
    });

    await step('5 rollback: confirm, dot back, newer card removed', async () => {
      if (await page.isDisabled(T('rollback'))) { await deployGood(); } // monitor may have ended on a fast mock
      const active = await activeCard();
      ok(active, 'no card carries traffic');
      const activeId = active.slice(5), env = activeId.includes('green') ? 'blue' : 'green';
      const standby = (await cardIds()).map((c) => c.slice(5)).find((c) => c !== activeId);
      await page.waitForSelector(`${T('rollback')}:enabled`);
      await page.click(T('rollback'));
      ok((await page.textContent(T('confirm-ok'))) === 'Confirm', 'confirm row missing');
      ok((await page.textContent('#releaseAsk .ask span')) === `Roll traffic back to ${standby}?`, 'rollback confirm text wrong');
      await clearLeft();
      await page.click(T('confirm-ok'));
      await page.waitForSelector(`${T('route-dot')}[data-env="${env}"]`, { timeout: LONG });
      await page.waitForSelector(T(active), { state: 'detached', timeout: 15000 });
      await didLeave(active);
      await lastSquare(env);
      await noErrorSquares('after rollback');
      await shot('5-rolled-back');
    });

    await step('6 End on standby: confirm, card removed', async () => {
      const { id } = await deployGood();
      const standby = (await cardIds()).map((c) => c.slice(5)).find((c) => c !== id);
      ok(await page.isDisabled(T(`end-${id}`)), 'End enabled on the live instance');
      await page.click(T(`end-${standby}`));
      ok((await page.textContent(`${T(`card-${standby}`)} .ask span`)) === `End ${standby}?`, 'end confirm text wrong');
      await clearLeft();
      await page.click(T('confirm-ok'));
      await page.waitForSelector(T(`card-${standby}`), { state: 'detached', timeout: 15000 });
      await didLeave(`card-${standby}`);
      await shot('6-ended');
    });

    await step('7 monitor reaches 0: standby card fades out', async () => {
      const { id } = await deployGood();
      const standby = (await cardIds()).map((c) => c.slice(5)).find((c) => c !== id);
      await page.waitForSelector(T('monitor'), { state: 'visible' });
      await clearLeft();
      await page.waitForSelector(T(`card-${standby}`), { state: 'detached', timeout: LONG });
      await didLeave(`card-${standby}`);
      await page.waitForSelector(T('monitor'), { state: 'hidden', timeout: 5000 });
      ok((await cardIds()).length === 1, 'more than one card left');
      await noErrorSquares('end of flow');
      await shot('7-final');
    });

    await step('8 websocket reconnects and a new state arrives', async () => {
      await page.evaluate(() => {
        window.__oldWs = window.__ws; window.__stateCount = 0; let cur = window.__ws;
        Object.defineProperty(window, '__ws', { configurable: true, get: () => cur, set: (v) => { cur = v; v.addEventListener('message', (e) => { try { if (JSON.parse(e.data).type === 'state') window.__stateCount++; } catch { /* ignore */ } }); } });
        window.__ws.close();
      });
      await page.waitForFunction(() => window.__ws !== window.__oldWs && window.__ws.readyState === 1 && window.__stateCount > 0, null, { timeout: 3500 });
    });
  } catch (e) { if (!e.reported) { failures++; console.log(`  FAIL ${tag} setup: ${e.message.split('\n')[0]}`); } }
  for (const p of problems) { failures++; console.log(`  FAIL ${tag} ${p}`); }
  await page.context().close();
}

async function reducedMotion(browser) {
  const ctx = await browser.newContext({ reducedMotion: 'reduce' });
  const page = await ctx.newPage();
  try {
    await page.goto(BASE);
    await page.waitForSelector(T('route-dot'));
    const d = await page.$eval(T('route-dot'), (e) => getComputedStyle(e).transitionDuration);
    if (!/^0(\.0+)?m?s(, ?0(\.0+)?m?s)*$/.test(d)) throw new Error(`transition-duration ${d}`);
    console.log('  ok   reduced-motion dot has no transition');
  } catch (e) { failures++; console.log(`  FAIL reduced-motion: ${e.message}`); }
  await ctx.close();
}

const browser = await chromium.launch();
for (const [w, h] of [[1280, 800], [390, 844]]) await runViewport(browser, w, h);
await reducedMotion(browser);
await browser.close();
console.log(failures ? `${failures} failure(s)` : 'ALL PASS');
process.exit(failures ? 1 : 0);
