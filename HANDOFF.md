# Hand-off: Blue-green deploy lab

Brief 07, built in auto mode. Go 1.26, Docker SDK, nginx 1.27. Plan: [PLAN.md](PLAN.md). Tickets and review record: [TICKETS.md](TICKETS.md).

## Run it

```bash
make up      # builds bg-app:latest and bg-controller:latest, starts controller + nginx; the controller starts inst-blue-001
# open http://localhost:8007
make down    # stops the controller, removes every bg.role=application container, compose down -v, deletes the upstream file
```

Other targets: `make test` (fast tests on fakes), `make test-int` (real Docker, test 34), `make logs`, `make scan`.
Click flow on the real stack: `node tests/clickflow.mjs http://127.0.0.1:8007` (about 4 minutes; `PLAYWRIGHT_PATH` overrides the Playwright import, `SHOTS_DIR` the screenshot folder).

If you edit `nginx/nginx.conf` while the stack runs, run `docker compose up -d --force-recreate nginx`: the file is a single-file bind mount, and an editor that replaces the file leaves nginx on the old inode. (`nginx/conf.d/`, the switched upstream, is a directory mount and does not have this problem.)

## What works

Driven in headless Chromium against the real stack at 1280×800 and 390×844, Auto on (2.5 s requests). Every step passed at both sizes:

| Step | Result on the real stack |
|---|---|
| 1. Load | Default release in the editor, `inst-blue-001` card, dot on Blue, no "Unsaved", squares blue, badge "Connected" |
| 2. Edit | "Unsaved" appears |
| 3. Deploy (v2 message) | Bar fills through the stages and turns green; `inst-green-002` card appears (provisioning, then active); dot slides to Green; new squares green, none red; Monitor 30s pill counts down |
| 4. Broken health (500) + Deploy | Three "Health check n/3 … 500" log lines, red bar, "Deployment failed: health checks did not pass", candidate card fades out; the dot never moved (watched the whole time) |
| 5. Rollback → Confirm | Row reads "Roll traffic back to inst-blue-001?"; dot slides back to Blue; the green card fades out; no red square |
| 6. End on the standby → Confirm | Card fades out |
| 7. Monitor reaches 0 | "Auto-terminating standby …", the standby card fades out |
| 8. WebSocket drop | Page reconnects after 1.5 s and gets a fresh state |
| Reduced motion | The dot has no transition |

Also checked with curl on the real stack: deploy `2.0` makes `/client/api/data` answer `2.0` from `inst-green-002`, rollback brings `1.0` back; `POST /internal/log` without the token → 401; a cross-site POST to `/api/restart` → 403; a WebSocket from a foreign Origin → 403; `make test` and `make test-int` green; `make scan` clean.

The "break it" rows (Slow start, Flaky, `docker stop` of the active during the monitor, `docker stop bg-nginx`, `/internal/log` without the token) were driven later; results are in [docs/HOW-IT-WORKS.md](docs/HOW-IT-WORKS.md) sections 6–8. PLAN.md's predictions column is still Darshan's to fill.

## Decisions made without asking

Full reasons in [PLAN.md → Decisions made without asking](PLAN.md#decisions-made-without-asking).

1. Go 1.26 (brief's language, installed version).
2. Name `blue-green-deploy-lab`.
3. Claude wrote all code; Darshan learns from the walkthrough.
4. The visualiser and the nginx config were rewritten from scratch in December 2026, inspired by the `DarshanGupta17/blue-green-deployment` repo; the Python backend was not ported. Page labels changed then (for example "Broken health (500)" is now "Failing health (500)"), and every control is at least 44 px high. The record below uses the labels of its day.
5. Dockerfile shape, Docker SDK options and nginx reload pattern copied from `auto-scaling-lab`; nothing imported.
6. One host port, 8007 (nginx on 127.0.0.1); the controller has no host port. That is how "controller binds to 127.0.0.1 only" is met.
7. `make up` builds `bg-app:latest`; the controller only checks it exists (no stale image).
8. Version number = deployment counter, committed only after a successful switch; cards show the manifest `version`.
9. The monitor runs after `completed`, so deploys and rollbacks work during it.
10. One standby at most: a successful deploy during the monitor replaces it.
11. One failed probe during the monitor triggers the auto-rollback.
12. Rollback probes the standby once and refuses (409) if it is unhealthy.
13. Rollback emits no stage events.
14. Log token: 32 random bytes per controller start, header `X-Log-Token`.
15. WebSocket library `github.com/coder/websocket`.
16. CodeMirror and fonts vendored; the page makes no request off its own origin.
17. The app image has no Docker `HEALTHCHECK`.
18. Reviews grouped: one reviewer agent covered several tickets, reporting per ticket.

Added during the build (TICKETS.md Notes): a failed rollback switch returns 409; a busy controller answers 409 even to a bad manifest; `seq` is not reset by a rollback (after rolling back from `002` the next deploy is `003`); env knobs that are 0 or invalid fall back to defaults.

## Review findings rejected

Detail in [TICKETS.md → Review](TICKETS.md#review).

- **PLAN.md names `auto-scaling-lab`.** Kept: it records where copied patterns came from. CLAUDE.md's rule covers imports and runtime references, and there are none.
- **Progress bar at 6% during `validating`, not 0%.** Kept: a 0% bar is invisible, so the start of a deploy would not show.
- **601–1100 px two-column layout (not in the spec).** Kept: three columns at that width squeeze the editor and cards; the desktop and under-600 px layouts are as the brief says.
- **Quote style differs between test scripts and `viz/app.js`.** Kept: .editorconfig sets none.

## Frontend to-do

Done in the UI revamp (`/ui-ux-pro-max`, after the hand-off): all ten items from the first pass.

1. Log lines no longer repeat the instance id: the ` · instance` suffix is skipped when the message already names it. Time sits in its own column, so wrapped lines stay readable on a phone.
2. Logs fill the free height on desktop; fixed 300 px box on phones.
3. The 30 squares are a 15-column grid right under the route, with a Blue / Green / Error legend; error squares are striped as well as red.
4. Sticky, compact top bar: the Monitor pill sits on the title row; the stage bar spans the width under it.
5. Client fields: Instance has a full-width row; HTTP and Latency stay at 28 px.
6. The editor height follows the JSON.
7. Buttons have distinct weights: Reset ghost, Rollback blue outline, Restart red outline, Deploy full-width primary.
8. Deploy is a full-width button under the other actions.
9. No empty band under the columns at 1280×800.
10. The route dot pulses during the `switching` stage. The serving colour's chip is filled, the idle one outlined; the live card has a ring.

Then replaced by the `/impeccable` redesign ("Midnight transit", design system in [DESIGN.md](DESIGN.md), product truth in [PRODUCT.md](PRODUCT.md)):

- nginx is an interchange, Blue and Green are two lines. The line carrying traffic is labelled PROGRAM with an amber ON AIR tally; the other is PREVIEW.
- On a real switch, the dot travels through the nginx ring and an amber TAKE flag shows there for 1.2 s.
- The last 30 responses are stops on one continuous line that bends back on itself. A failed response is a scarlet diamond. "Good service" or "N failed of last M" sits above it.
- Midnight rail with the stage bar and the Monitor countdown as an amber station-clock figure.
- Instances are rows on a line, not cards. The row carrying traffic sits on a band in its line colour.
- Fonts: Hanken Grotesk and JetBrains Mono, vendored. IBM Plex removed.
- A page opened mid-deploy shows the bar with the controller's status line until the next stage event arrives.

Left open: the full-page phone screenshot shows the sticky header mid-page (capture artefact only); the release panel is shorter than the client panel at 601–1100 px, leaving a gap under it.

## Next

`docs/HOW-IT-WORKS.md` is written. Left for Darshan: WALKTHROUGH.md, the PLAN.md predictions column and "Core rule in my own words".
