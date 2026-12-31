# Tickets: Blue-green deploy lab

Vertical slices from [PLAN.md](PLAN.md). A ticket starts only when every ticket in "Blocked by" is done.

How to work a ticket:
1. Set its status to `in progress`.
2. Write the failing tests first, then the code, until the ticket's tests and all earlier tests pass (`make test`).
3. Commit with the ticket id in the message, e.g. `T3: deploy state machine on fakes`.
4. Set its status to `done`, fill in the commit hash, and add one line to "Notes" for anything the next ticket must know.

Run mode: two lanes. Lane A is the backend chain T1 to T7, in order. Lane B is T8, built in a worktree against the API contract in PLAN.md with a mock server, once T0 is done. After the tickets: spec review and standards review on each ticket's diff, findings applied. Then merge Lane B, drive the click flow on the real stack, and push once at the end.

| # | Ticket | Blocked by | Lane | Status | Commit |
|---|---|---|---|---|---|
| T0 | Scaffold | none | – | done | cae7531 |
| T1 | Release manifest and validation | T0 | A | done | 20d94ad |
| T2 | App instance | T1 | A | done | c19c2de |
| T3 | Deploy state machine on fakes, event log | T1 | A | done | e378d79 |
| T4 | Rollback, terminate, restart, monitor | T3 | A | done | b68fc86 |
| T5 | nginx switch and Docker runtime adapters | T3 | A | done | 0e3637c |
| T6 | HTTP API, WebSocket, client relay, log ingestion | T4 | A | done | 0988ff7 |
| T7 | Controller wiring, real stack, README | T2, T5, T6 | A | done | cd3b2db |
| T8 | Visualiser | T0 | B | done | 4be8acc |

## What each ticket delivers

**T0 Scaffold.** From `~/Developer/system-design`, run `bin/new-project.sh 07 blue-green-deploy-lab go "Blue-green deploy lab"`. It keeps this PLAN.md and TICKETS.md and creates the private GitHub repo. Then:
- `server/go.mod` (module `bluegreenlab`, Go 1.26); `server/Dockerfile` with a shared build stage and two `FROM scratch` targets, `app` and `controller`; the controller target has a `HEALTHCHECK` on `/controller healthcheck`.
- Stub `cmd/app` (serves `/health-check` 200 on `:8000`) and stub `cmd/controller` (serves `GET /api/state` with a fixed body and `/healthz` on `:8080`; writes `nginx/conf.d/active-upstream.conf` with `server 127.0.0.1:65535;` so nginx starts).
- `nginx/nginx.conf` with the routes in PLAN.md; `nginx/conf.d/.gitkeep`; `compose.yaml` with `app-image` (profile `build`, image `bg-app:latest`), `controller` (container `bg-controller`, Docker socket, `./nginx/conf.d:/nginx/conf.d`), `nginx` (container `bg-nginx`, `127.0.0.1:${HOST_PORT:-8007}:80`, depends on controller healthy, compose healthcheck), network `bg-net`; the template's `postgres` service removed.
- Makefile: `up` = `docker compose --profile build build` then `docker compose up -d --wait`; `down` stops the controller, removes containers labelled `bg.role=application`, `docker compose down -v`, deletes `nginx/conf.d/active-upstream.conf`; `test-int`, `dev` (attached), `logs`.
- `.env.example` with the brief's settings and `HOST_PORT=8007`; `.gitignore` adds `nginx/conf.d/active-upstream.conf*` and `nginx/conf.d/.upstream-*`; CLAUDE.md ports line says API/page 8007 via nginx, mock 5107, no Postgres or Redis.

Done when `make up` reports controller and nginx healthy, `curl localhost:8007/api/state` returns 200 JSON, `curl localhost:8007/` returns the placeholder page, and `make down` leaves no `bg-net` and no container labelled `bg.role=application`.

**T1 Release manifest and validation.** `internal/release`: `Release`, `Default`, `Parse`, `FieldError`. Tests 1–9.

**T2 App instance.** `internal/app` and the real `cmd/app`. Tests 10–12. Done when `docker compose --profile build build app-image` then `docker run --rm -e RELEASE_JSON='…' -p 127.0.0.1:18007:8000 bg-app:latest` answers `/api/data` with the manifest's message.

**T3 Deploy state machine on fakes, event log.** `internal/events` (ring of 120, subscribers) and `internal/deploy` (seams `Runtime`, `Switch`, `Prober`, `Clock`; records; Startup; Deploy with stages; operation lock; `seq`). Tests 13–18.

**T4 Rollback, terminate, restart, monitor.** In `internal/deploy`. Tests 19–26.

**T5 nginx switch and Docker runtime adapters.** `internal/nginxswitch` (render, atomic write, test, reload, restore) and `internal/dockerrt` (`Runtime` on the Docker SDK, exec into `bg-nginx`, HTTP `Prober`). Tests 27–28; test 34 behind the `integration` build tag (`make test-int`).

**T6 HTTP API, WebSocket, client relay, log ingestion.** `internal/api`: every route in PLAN.md's contract. Tests 29–33.

**T7 Controller wiring, real stack, README.** Real `cmd/controller`: env settings, log token, image check, Startup, 2 s docker-status refresh, HTTP server, `healthcheck` subcommand. README: what it shows, run, cleanup, the failure to inject, and that the Docker socket mount is for local dev only. Done when, on `make up`: `/api/state` shows `inst-blue-001` active; `POST /api/deploy` with `version` `2.0` makes `/client/api/data` return version `2.0` from `inst-green-002`; `POST /api/rollback` makes it return `1.0` again; a deploy with `health_status` 500 leaves Blue serving; `POST /internal/log` without the token gives 401.

**T8 Visualiser.** `viz/index.html`, `app.js`, `style.css`, vendored CodeMirror 5.65.16 (core, JSON via `mode/javascript`) and fonts. Everything in PLAN.md's Visualiser section. Built against `tests/mock/server.mjs` (Node 24, no dependencies, port 5107): serves `viz/`, implements every route in the contract with an in-memory copy of the rules (deploy stages ~1 s apart, a health failure when `health_status` is not 200, a 10 s monitor so the flow is quick), a hand-written WebSocket upgrade that sends server-to-client text frames, and `/client/api/data` answering from the active colour. Done when the brief's click flow 1–7 works on the mock at desktop width and 390 px.

## Notes

- T0: `make up` builds `bg-app:latest` (compose service `app-image`, profile `build`) and `bg-controller:latest`. The stub controller writes `upstream application { server 127.0.0.1:65535; }` so nginx starts; `/api/data` is 502 until T7.
- T1: `release.Parse` returns `*FieldError{Field, Reason}` for every failure; `Field` is empty for syntax errors and trailing data (map to 400 with an empty `field`). Limits count runes, not bytes.
- T2: app logs via `app.RequestLogger`; `app.NewHTTPLogger(controllerURL, token)` is the real one. `cmd/app` env: RELEASE_JSON, INSTANCE_ID, ENVIRONMENT, CONTROLLER_URL, LOG_TOKEN. Health body is `{status, instance_id}` and its HTTP code equals `status`.
- T3: `deploy.Controller` API: `Startup`, `Deploy(raw) (id, err)` (errors: `*release.FieldError` 400, `*ConflictError{Msg}` 409, other 500), `State()`, `RequestLog`, `RefreshDockerStatus`, `Wait`, `Close`. Hub (`events.Hub`) `Msg` types: log, stage, state (state is only a nudge: the API reads `State()`). Every stage is also a log line and sets `last_status`. Deploy takes the lock before validating, so a busy controller answers 409 even for a bad manifest. Record fields exposed in State are zero-null safe: `active_instance_id`, `standby_instance_id`, `live_release` are JSON null when absent.
- T4: Controller adds `Rollback() (id, err)`, `Terminate(id) (id, err)` (`ErrNotFound` 404, `*ConflictError` 409), `Restart() (release, err)`. A rollback whose switch fails is a 409 too (the contract lists no other code). Monitor tests step a gated fake clock; `Wait()` joins the monitor, so only call it once the monitor can end. Terminate refusals are logged at warn but do not change `last_status`.
- T5: `nginxswitch.Switch{Dir, Nginx, Exec}` needs an `Execer`; `dockerrt.Runtime` is that Execer and the deploy.Runtime (`dockerrt.New(image)`, `HasImage()`, `Close()`); `dockerrt.NewHTTPProber(timeout)` is the Prober. Exec errors: `nginxswitch.ErrNotRunning` (container absent or stopped: only the file is written); any other error (`ErrExit` or an exec failure) restores the previous file and reloads it, joining a restore failure into the error. Test 34 skips itself if bg-app:latest is missing; it uses its own network `bg-inttest-net` and never calls RemoveAll.
- T6: WS frames: `{type:state,state}`, `{type:log,entry}`, `{type:stage,stage,message,level}`; state frames are coalesced to one per 100 ms, the first frame on connect is immediate. 400 body is `{error, field, reason}`; a body that is not JSON or lacks `release` gives field `release`; syntax errors in the manifest give an empty `field`. WS uses the default same-origin check (nginx sends `Host $http_host`, with the port); the whole handler sits behind `http.NewCrossOriginProtection` (403 on cross-site POSTs). `api.New(Config{Svc, Hub, LogToken, NginxURL})` also serves `GET /healthz`.
- T7: Controller listens on :8080 at once but `/healthz` is 503 until Blue is live. Deploy takes ~6 s with the default settings only when health fails; a healthy candidate passes on the first probe (about 1 s total), so `monitoring` and `completed` stages follow `switching` almost at once. After a rollback `seq` is not reset, so the next deploy after rollback from 002 is 003. Env knobs are ignored when 0 or invalid (defaults apply).

## Review

Each ticket's diff had a spec review and a standards review (grouped: one spec reviewer for T1–T4, one for T5–T7, one standards reviewer for T1–T7, one spec+standards reviewer for T8, each reporting per ticket). Backend findings applied on `main`, visualiser findings on `viz` (ac6c1fb, 8ded5d0), merged at 0ed828b.

Visualiser and click flow (ac6c1fb, 8ded5d0):
- Page boots even when the first fetches fail: handlers and editor first, fetch retry every 1.5 s, WS state fills the page.
- Log lines always `message · instance`, except request entries; presets refuse text that is not JSON; `level`, `request_count` and the card colour class are whitelisted before they reach HTML.
- Under reduced motion removed cards leave at once.
- Mock: malformed URL gives 400; static root check uses `ROOT + path.sep`.
- Click flow: Playwright path from `PLAYWRIGHT_PATH` with a clear error; screenshots to `SHOTS_DIR`; asserts confirm-row text, `.leaving` fade, dot never moves during the broken deploy (MutationObserver), bar colours by computed style, card phases, WS reconnect, phone order, font sizes, reduced motion.
- Found on the real stack (e31a1cf): the click flow raced a Blue card left from the previous run; it now waits for the `/api/restart` response.

Reversed later: the review asked for ` · instance` on every log line; the UI revamp skips it when the message already names the instance, because the doubled id was the top item on the hand-off's frontend to-do. The brief's format still holds for every other line.

Rejected, with reasons:
- PLAN.md decision 5 names `auto-scaling-lab` (standards review: "no reference to sibling folders"). Kept: it records where copied patterns came from. CLAUDE.md's rule is about code imports and runtime references, and there are none.
- Progress bar minimum width 6% during `validating` (spec says index/5 = 0%). Kept: a 0% bar is invisible, so the user could not see that a deploy started.
- The 601–1100 px two-column layout (not in the spec). Kept: three columns at 700 px squeeze the editor and cards below readable width; the brief's desktop and under-600 px layouts are unchanged.
- Quote style differs between `tests/*.mjs` and `viz/app.js`. Kept: .editorconfig sets no quote style, and the files are independent.

Backend:
- 1 Monitor clears `monitor_remaining`/`monCancel` on every non-cancelled exit; refused auto-rollback is an error status (8938f87)
- 2 Refused rollback logs "Rollback started" plainly and sets `last_status` to the refusal at error (8938f87)
- 3 Rollback marks the old active `terminating`, no traffic, in the promoting `mu` block (8938f87)
- 4 Monitor re-checks ctx after the probe, before logging the auto-rollback (8938f87)
- 5 `busy` and the semaphore change together under `mu` in acquire/release (8938f87)
- 6 `dockerrt.Create` force-removes a leftover container of the same name (cf251d8)
- 7 `nginxswitch` restores the old file on every error except `ErrNotRunning` (1953d1f)
- 8 Hub drops and closes a subscriber whose buffer is full (eb63491)
- 9 `release.Parse` rejects mis-cased keys (0d15786)
- 10 Relay sets Content-Type only when nginx sent one (f712170)
- 11 CSRF: `http.NewCrossOriginProtection` around the handler (f712170)
- 12 WebSocket origin check on; nginx `Host $http_host` for controller locations (f712170)
- 13, 14 Why-comments and interface/Config doc comments in `deploy` (8938f87)
- 15 `appPort` const and nginx -t/restore comments (1953d1f)
- 16 Limit and doc comments in `release` (0d15786)
- 17 README: Blue failing its health checks makes `make up` fail; see `make logs` (0bd48ae)

### Review of the UI work since the hand-off (c7bf9ca..d5aa17e)

Two-axis review (standards, spec) of the `/ui-ux-pro-max` revamp and the `/impeccable` redesign.

Applied:
- TAKE flag showed during the `switching` stage, before nginx had moved traffic (PRODUCT principle 4, "never pre-animate a switch"). It now shows only after the state reports traffic on the other line; `switching` keeps the amber pulse.
- The interchange pulse could loop forever if a stage event was missed. `applyState` clears `switching` whenever no deploy is running.
- The editor coloured strings green and numbers blue, against DESIGN.md's Two Lines Rule. Now ink and slate.
- Six one-off hex colours and `#fff` became tokens (`--fill`, `--fill-hover`, `--gutter`, `--ink-3`, `--rail-ok`, `--rail-bad`, `--enamel`), listed in DESIGN.md.
- The interchange ring's colour change used the 150 ms hover speed; it is a state change, so 450 ms.
- `renderLogs` no longer throws on a log entry without a message.
- `.badge-ok` and `.badge-green` merged; the dead `topbar` class removed; `updateService()` split out of `addSquare`.

Rejected, with reasons:
- Legend says "Failed", the old hand-off line said "Error". Kept: "Failed" matches the log and status wording ("Deployment failed").
- Brief says "one card per instance"; the redesign draws rows. Kept: every field and button of the card is still there; the finish review asked for rows because cards inside a panel are nested cards.
- The bar sits at 6% for a page opened mid-deploy. Kept: the state has no stage field, and guessing one would show a step that may not be running.
- Tagline, "Presets" / "Last response" labels, empty-state text, Program / Preview / On air / Take. Kept: the surface brief asks for the role labels; the rest name what a demo viewer sees.
- 15 `.sq:nth-child` rules tied to 30 stops. Kept: CSS cannot reverse a grid row's flow otherwise, and 30 is fixed by the brief.
- Spacing values off the 6/8/12/16/20 rhythm, the repeated diamond shape, the badge override chain, test colour literals duplicating tokens. Kept: cosmetic or deliberate, no behaviour change.
- The switch's knob uses the 150 ms press speed. Kept: it is press feedback.
