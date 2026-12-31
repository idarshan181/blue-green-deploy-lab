# Plan: Blue-green deploy lab

Brief: `docs/BRIEF.md` (copied from `documentation/briefs/07-blue-green.md` by `new-project.sh`).

Language: **Go**, as the brief says. Inspired by `github.com/DarshanGupta17/blue-green-deployment` (Python/FastAPI), mainly its page layout. Claude writes all code; Darshan does the walkthrough at the end, then we write the learning doc together.

## Core rule in my own words

(Darshan writes this after the walkthrough: why traffic moves only after the new colour passes health checks, why the old colour stays as a standby for a while, and why nginx reads a whole directory instead of one file.)

## Environment (overrides the brief)

| Thing | Brief says | This repo |
|---|---|---|
| Go | 1.23 | 1.26 (`golang:1.26-alpine` build stage, `FROM scratch` runtime) |
| Docker | Docker Desktop | native Docker Engine 29 in WSL, `/var/run/docker.sock`, Docker SDK `github.com/docker/docker` v28.5.2 with `client.FromEnv` and `client.WithAPIVersionNegotiation()` |
| Host port | 8081 (nginx) and 8080 (controller) | **8007 only**: nginx on `127.0.0.1:8007` serves the page and proxies the controller. The controller has no host port. 5107 is used only by the Lane B mock server. |
| Postgres / Redis | none | none. The template's `postgres` service is removed. |
| CodeMirror | from cdnjs | CodeMirror 5.65.16 files vendored into `viz/vendor/` (everything runs offline) |
| Shell | PowerShell | WSL, `make up / down / test / test-int / dev / logs / scan` |

**One command runs everything.** `make up` builds the `bg-app:latest` and controller images, then starts `controller` and `nginx`. The controller starts `bg-inst-blue-001` itself. Open `http://localhost:8007`.

**Cleanup.** `make down` stops the controller first (so it cannot start more containers), removes every container labelled `bg.role=application`, runs `docker compose down -v`, and deletes `nginx/conf.d/active-upstream.conf`.

## Design

### Containers

| Container | Image | Role |
|---|---|---|
| `bg-controller` | `bg-controller:latest` (`server/Dockerfile`, target `controller`) | HTTP + WebSocket on `:8080` inside the network; Docker socket mounted (local dev only); `./nginx/conf.d` mounted read-write at `/nginx/conf.d` |
| `bg-nginx` | `nginx:1.27-alpine` | the traffic switch; `127.0.0.1:8007:80`; `./nginx/nginx.conf` read-only; the **directory** `./nginx/conf.d` at `/etc/nginx/conf.d`; `./viz` at `/usr/share/nginx/html` |
| `bg-inst-<colour>-<NNN>` | `bg-app:latest` (target `app`) | one app instance, started by the controller on network `bg-net`, listens on `:8000` |

`bg-app:latest` is built by a compose service `app-image` under profile `build`. `make up` runs `docker compose --profile build build` first, so the image is always current. At startup the controller only checks that the image exists and exits with "image bg-app:latest missing: run make up" if not.

nginx routes:

| Location | Goes to |
|---|---|
| `= /api/data` | `upstream application` (the colour serving traffic) |
| `/api/`, `/client/`, `/internal/` | `http://controller:8080` |
| `= /ws` | `http://controller:8080/ws` with WebSocket upgrade headers, `proxy_read_timeout 1h` |
| `/` | static files from `viz/` |

### Modules (Go module `bluegreenlab`, in `server/`)

1. **`internal/release`**: the manifest. `type Release struct { Version, Message string; HealthStatus, StartupDelayMS, LatencyMS int; ErrorRate float64 }` with JSON tags from the brief; `Default()`; `Parse([]byte) (Release, error)` decodes strictly (`DisallowUnknownFields`, one JSON object, nothing after it) and validates. A bad manifest returns `*FieldError{Field, Reason}`.
2. **`internal/app`**: the instance's HTTP handler. `New(cfg Config) http.Handler` with `Config{Release, InstanceID, Environment, Started time.Time, Now func() time.Time, Sleep func(time.Duration), Rand func() float64, Logger RequestLogger}`. `cmd/app` reads `RELEASE_JSON`, `INSTANCE_ID`, `ENVIRONMENT`, `CONTROLLER_URL`, `LOG_TOKEN` and listens on `:8000`.
3. **`internal/deploy`**: the controller's state machine. No Docker, no HTTP, no real time: everything goes through the seams below. Owns the instance records, the active and standby pointers, the deployment counter, the monitor, and the event log.
4. **`internal/events`**: ring of the last 120 log entries, subscribers for `state`, `log` and `stage` messages.
5. **`internal/nginxswitch`**: the real `Switch`: render, atomic write, `nginx -t`, reload, restore.
6. **`internal/dockerrt`**: the real `Runtime` on the Docker SDK, and the `nginx` exec used by `nginxswitch`.
7. **`internal/api`**: the HTTP contract below, WebSocket hub, `/client/api/data` relay, `/internal/log` ingestion.

### Seams

| Seam | Real adapter | Fake (tests) |
|---|---|---|
| `Runtime`: `Create(spec) (containerName, error)`, `Remove(containerName)`, `RemoveAll()` (label `bg.role=application`), `Status(containerName) string` (Docker state: running, exited, missing) | `internal/dockerrt` | in-memory map, scripted errors, records calls |
| `Switch`: `Point(containerName) error` | `internal/nginxswitch` (+ exec from `dockerrt`) | records every target, scripted error |
| `Prober`: `Health(containerName) (status int, err error)` = `GET http://<container>:8000/health-check`, `HEALTH_TIMEOUT_SEC` timeout | `net/http` | per-container scripted status sequence |
| `Clock`: `Now()`, `Sleep(ctx, d) error` | `time` | records every sleep; tests step it by hand |

`spec` for `Create`: instance id, environment, release JSON, log token, controller URL, network. The real adapter adds the brief's limits: 128 MB memory, 0.5 CPU (`NanoCPUs 5e8`), `SecurityOpt no-new-privileges`, label `bg.role=application`, plus labels `bg.instance` and `bg.environment`. Container name = `bg-` + instance id.

### State

Instance record (JSON names in the API):

| Field | Values |
|---|---|
| `instance_id` | `inst-<colour>-<NNN>`, e.g. `inst-blue-001` |
| `environment` | `blue`, `green` |
| `version` | the manifest's `version` |
| `release` | the manifest it runs |
| `phase` | `provisioning`, `active`, `standby`, `unhealthy`, `terminating`, `terminated` |
| `health` | `unknown`, `healthy` (a failed instance shows as `phase` `unhealthy`; its `health` stays `unknown`) |
| `traffic` | bool |
| `request_count` | from `/internal/log` |
| `docker_status` | from `Runtime.Status`, refreshed every 2 s |
| `created_at` | RFC 3339 |

Controller state: the records (a record leaves the list once its container is removed), `active_id`, `standby_id`, `seq` (last committed deployment number), `busy` (`deploy`, `rollback`, `restart`, `terminate` or empty), `monitor_remaining` (seconds, 0 when off), `last_status {message, level}`.

### Rules (`internal/deploy`)

Settings from env: `HEALTH_INTERVAL_SEC=3`, `HEALTH_MAX_ATTEMPTS=3`, `HEALTH_TIMEOUT_SEC=3`, `MONITOR_SECONDS=30`.

**One operation at a time.** Deploy, rollback, restart and terminate take one operation lock. An HTTP call that finds it held gets 409: "Deployment already in progress" while a deploy runs, else "Another operation is in progress". The monitor waits for the lock instead of failing.

**Next colour** = the opposite of the active record's environment (`blue` if there is no active record).

**Deployment number.** The candidate's id uses `seq + 1`. `seq` is set to that number only after the switch succeeds. A failed deploy removes its container, so the next attempt reuses the same number and numbers never skip.

**Startup** = Restart without the HTTP call: remove every labelled container, then start `inst-blue-001` with `release.Default()`, health-check it (same loop as deploy), `Switch.Point` it, mark it `active`, `seq = 1`, log "Initial Blue is live".

**Deploy** (stage events in order):
1. `validating`: `release.Parse`. Invalid → stage `failed`, 400 `{field, reason}`, nothing else changes.
2. `creating`: candidate `inst-<next colour>-<seq+1>`, phase `provisioning`, `Runtime.Create`. The HTTP call returns 202 `{instance_id}` here; the rest runs in the background with the lock held.
3. `health`: up to `HEALTH_MAX_ATTEMPTS` probes, `HEALTH_INTERVAL_SEC` apart, no sleep after the last. Only status 200 passes. Each attempt logs "Health check <n>/<max> for <id>: <status or error>".
4. Fail → phase `unhealthy`, stage `failed` "Deployment failed: health checks did not pass", `Runtime.Remove`, the record leaves the list. `Switch` is not called.
5. `switching`: `Switch.Point(candidate)`. On error → stage `failed` "Deployment failed: traffic switch failed: <err>", candidate removed, active unchanged. On success: if a standby already exists it is terminated first ("Replacing standby <id>"), the old active becomes `standby` with `traffic=false`, the candidate becomes `active` with `traffic=true` and `health=healthy`, `seq` is committed.
6. `monitoring`: start the monitor (below).
7. `completed`, "Deployment completed: <id> is live". The lock is released; the monitor keeps running.

**Monitor.** Runs for `MONITOR_SECONDS`, once a second: `monitor_remaining` counts down (state pushed each second), the active record is probed once. A failed probe (non-200 or error) → log "Auto-rollback during monitor", take the lock, roll back. At zero → take the lock, "Auto-terminating standby <id>", terminate the standby. A new successful deploy, a rollback, a terminate of the standby, or a restart cancels the running monitor.

**Rollback**: allowed while a standby exists (else 409 "No standby to roll back to"). Log "Rollback started", probe the standby once (non-200 → 409 "Standby <id> is not healthy", nothing changes), `Switch.Point(standby)`, standby becomes `active` with `traffic=true`, the old active becomes `terminating` with `traffic=false` and is removed, `standby_id` cleared, monitor cancelled, log "Rollback completed". 200 `{instance_id}` of the new active.

**Terminate**: refuse when the record has `traffic=true` and `health=healthy` (409 "Cannot terminate the only healthy production instance"). Else phase `terminating`, `Runtime.Remove`, record leaves the list, `standby_id` cleared if it pointed there (and the monitor cancelled), `active_id` cleared if it pointed there.

**Restart**: cancel the monitor, `Runtime.RemoveAll`, clear records, pointers and counters, then the Startup steps. 200 `{release}` with the default manifest.

**Logs.** Each entry is `{timestamp, level, message, instance_id}` (`level`: info, warn, error, success). Request entries from `/internal/log` read `inst GET /api/data - 200 (12ms)` with `instance_id` set and add 1 to that record's `request_count`.

### App instance (`internal/app`)

- `GET /health-check`: 503 until `startup_delay_ms` has passed since start, then the manifest's `health_status`. Body `{status, instance_id}`.
- `GET /api/data`: sleeps `latency_ms`; with probability `error_rate` → 500 `{error: "simulated failure", instance_id, environment, version}`; else 200 `{message, version, environment, instance_id}`.
- Every request except `/health-check` sends `{instance_id, method, path, status, ms}` to `CONTROLLER_URL/internal/log` with header `X-Log-Token`, in a goroutine, 2 s timeout, errors ignored.

### nginx switch (`internal/nginxswitch`)

`Point(name)`: write `upstream application { server <name>:8000; }` to a temp file in `/nginx/conf.d`, rename it over `active-upstream.conf`, `nginx -t`, then `nginx -s reload`, both by Docker exec in `bg-nginx`. If either fails: rename the previous file back and reload, return the error. If `bg-nginx` is not running, only write the file and return success: nginx reads it when it starts. This is meant for the first startup, but the code does not tell the cases apart, so a deploy while `bg-nginx` is stopped also reports completed. compose starts nginx after the controller is healthy, and the controller turns healthy only once Blue is live and the file is written.

The `/client/api/data` relay uses an `http.Client` with keep-alives off, so an nginx reload can never close a pooled connection under it (that would show as a red square).

## API contract

Everything is served on `http://localhost:8007` through nginx.

| Method | Path | Request | Response |
|---|---|---|---|
| GET | `/api/state` | | 200 `State` (below) |
| GET | `/api/default-release` | | 200 `Release` |
| POST | `/api/deploy` | `{"release": Release}` | 202 `{"instance_id"}`; 400 `{"error", "field", "reason"}`; 409 `{"error"}` |
| POST | `/api/rollback` | | 200 `{"instance_id"}`; 409 `{"error"}` |
| POST | `/api/restart` | | 200 `{"release": Release}`; 409 `{"error"}` |
| POST | `/api/terminate` | `{"instance_id"}` | 200 `{"instance_id"}`; 404 `{"error"}` unknown id; 409 `{"error"}` refused or busy |
| GET | `/client/api/data` | | the app's status and body from `http://nginx/api/data`, header `X-Latency-Ms: <int>`; 502 `{"error"}` when nginx cannot be reached |
| POST | `/internal/log` | header `X-Log-Token`, `{"instance_id","method","path","status","ms"}` | 204; 401 `{"error":"invalid log token"}` without the right token |
| WS | `/ws` | | messages below |

`State`:

```json
{
  "instances": [{"instance_id": "inst-blue-001", "environment": "blue", "version": "1.0",
                 "release": {}, "phase": "active", "health": "healthy", "traffic": true,
                 "request_count": 12, "docker_status": "running", "created_at": "2026-12-07T10:00:00Z"}],
  "active_instance_id": "inst-blue-001",
  "standby_instance_id": null,
  "busy": "",
  "deploy_busy": false,
  "rollback_busy": false,
  "rollback_available": false,
  "monitor_remaining": 0,
  "live_release": {},
  "last_status": {"message": "Initial Blue is live", "level": "success"},
  "logs": [{"timestamp": "2026-12-07T10:00:00Z", "level": "info", "message": "…", "instance_id": ""}]
}
```

`live_release` is the active record's manifest (the "Not live" badge compares the editor with it). `logs` holds the last 120 entries.

WebSocket messages (JSON text frames, server to client only):

- `{"type": "state", "state": State}`: on connect and after every change (at most one per 100 ms).
- `{"type": "log", "entry": LogEntry}`
- `{"type": "stage", "stage": "validating|creating|health|switching|monitoring|completed|failed", "message", "level"}`

WebSocket library: `github.com/coder/websocket`.

## Visualiser (`viz/`)

Plain HTML/CSS/JS, no build step, light theme (briefs README). The page was rewritten from scratch in December 2026 and was inspired by `DarshanGupta17/blue-green-deployment`. Everything on the brief's Screen list:

- Three columns on desktop (`1fr 1.1fr 0.9fr`): Next release, Containers + Event log, Test client. Under 600 px one column in the order Test client, Next release, Containers, Event log.
- Top bar: progress bar with stage label (hidden when idle; width = stage index / 5 over validating..completed; green at `completed`, red at `failed`; hides 2.2 s after the end); "Watching 30s" pill counting down from `monitor_remaining`.
- Next release: CodeMirror 5 in JSON mode; "Not live" badge when the editor's parsed JSON differs from `live_release`; preset chips "Version 2 greeting" (version `2.0`, message "Hello from version 2"), "Failing health (500)", "8 s warm-up", "20% request errors" (each edits the current text); buttons "Reset", "Rollback" (enabled only when `rollback_available`), "Restart" (red), "Deploy" (primary). Text that is not JSON is refused in the page with "Release is not valid JSON". Status line green or red.
- Containers: one card per record: id, colour badge, health badge, phase badge, "traffic" badge, `v<version> · <docker_status> · <N> req · <HH:MM:SS>`; buttons "Logs" (sets the log filter) and "End" (disabled when `traffic && health == healthy`). New cards fade in, removed cards fade out (300–600 ms).
- Event log: filter select "Every instance" + each instance; last 120 lines coloured by level, auto-scroll. `[HH:MM:SS] message · instance` or, for request entries, `[HH:MM:SS] inst GET /api/data - 200 (12ms)`.
- Test client: connection badge (Ready / Requesting / Connected / Degraded / Error); route "Blue" chip, a line with a dot, "Green" chip (the dot follows `active` environment, 450 ms slide); fields Answered by, Release, Line, Status, Took; "Send one request"; toggle "Every 2.5 s"; last response JSON; a row of the last 30 responses as squares coloured by environment, red for errors.
- Rollback, Restart and End confirm inline: "Roll traffic back to <id>? Confirm / Cancel".
- WebSocket reconnects 1.5 s after a drop. Every animation respects `prefers-reduced-motion`.
- Stable hooks for the click-flow script: `data-testid` on the editor, each button, each card (`card-<instance_id>`), the dot, the squares row, the progress bar, the monitor pill.

## Test cases (numbers from the brief)

Fast tests use the fakes; `make test` runs them. The integration test runs on real Docker with `make test-int`.

| # | Test | Where |
|---|---|---|
| 1 | `Default()` parses and validates | release |
| 2 | `version`: `""` and 17 chars rejected, 16 chars accepted | release |
| 3 | `message`: 201 chars rejected, 200 accepted | release |
| 4 | `health_status`: 199 and 600 rejected, 200 and 599 accepted | release |
| 5 | `startup_delay_ms`: -1 and 20001 rejected, 0 and 20000 accepted | release |
| 6 | `latency_ms`: -1 and 5001 rejected, 5000 accepted | release |
| 7 | `error_rate`: -0.01 and 1.01 rejected, 0 and 1 accepted | release |
| 8 | unknown field `"foo"` rejected with field `foo` | release |
| 9 | wrong type (`"health_status": "200"`) rejected with field `health_status`; trailing data rejected | release |
| 10 | `/health-check` is 503 before `startup_delay_ms`, then `health_status` | app |
| 11 | `/api/data` sleeps `latency_ms`, returns the four fields; `error_rate` 1 gives 500, 0 gives 200 | app |
| 12 | `/api/data` sends a request log with the token; `/health-check` sends none | app |
| 13 | Startup creates `inst-blue-001`, points the switch at it, logs "Initial Blue is live" | deploy |
| 14 | Deploy success: stages in order, candidate `inst-green-002` active with traffic, Blue `standby` without traffic, switch called once with the candidate | deploy |
| 15 | Health failure (`health_status` 500): 3 probes, 2 sleeps of 3 s, stage `failed` with "Deployment failed: health checks did not pass", candidate removed, switch not called, Blue still active | deploy |
| 16 | Numbers do not skip: success (`002`), failure (`003` tried and removed), success is `003` | deploy |
| 17 | A second deploy while one runs is refused with "Deployment already in progress" | deploy |
| 18 | Switch error: stage `failed`, candidate removed, active unchanged, `seq` unchanged | deploy |
| 19 | Rollback restores the previous active, removes the newer one, logs "Rollback started" and "Rollback completed", `rollback_available` false after | deploy |
| 20 | Rollback with no standby is refused | deploy |
| 21 | Terminate refuses the only healthy live instance with "Cannot terminate the only healthy production instance" | deploy |
| 22 | Terminate the standby clears `standby_id` and stops the monitor | deploy |
| 23 | Monitor at zero terminates the standby with "Auto-terminating standby <id>" | deploy |
| 24 | A failed probe during the monitor logs "Auto-rollback during monitor" and rolls back | deploy |
| 25 | A second successful deploy during the monitor replaces the standby (one standby at most) | deploy |
| 26 | Restart removes every labelled container, resets the counter, starts `inst-blue-001` again | deploy |
| 27 | Render gives `upstream application { server bg-inst-green-002:8000; }` | nginxswitch |
| 28 | `nginx -t` failure or reload failure puts the previous file back and reloads; first-start (nginx not running) only writes | nginxswitch |
| 29 | `POST /api/deploy`: 400 with field and reason, 409 when busy, 202 with `instance_id` | api |
| 30 | `/internal/log` without the token is 401; with it 204 and `request_count` + 1 | api |
| 31 | `/api/rollback` 409 when unavailable; `/api/terminate` 409 with the reason, 404 for an unknown id | api |
| 32 | `/client/api/data` relays status and body and sets `X-Latency-Ms` (fake nginx via `httptest`) | api |
| 33 | `/ws` sends `state` on connect, then `log` and `stage` messages | api |
| 34 | Real Docker: `Create` gives a running container with label `bg.role=application`, 128 MB, 0.5 CPU, `no-new-privileges`, `RELEASE_JSON` env; `Remove` deletes it | dockerrt, `integration` tag |

Real-stack acceptance (driven in headless Chromium, desktop and 390 px): the brief's click flow 1–7, and with Auto on through a deploy and a rollback the last 30 squares hold no red.

## Failure modes to inject

| Failure | My prediction | What actually happened |
|---|---|---|
| "Failing health (500)" preset, Deploy | | |
| "8 s warm-up" preset, Deploy (the health window is about 6 s: 3 probes, 3 s apart) | | |
| "20% request errors" preset, Deploy, Auto on | | |
| `docker stop` the active container during the 30 s monitor | | |
| `docker stop bg-nginx`, then Send one request | | |
| POST `/internal/log` with curl and no token | | |

## Who writes what this time

- Tests: Claude
- Core: Claude (Darshan learns from the walkthrough and the learning doc)
- Visualiser: Claude

## Decisions made without asking

Auto mode: each decision below is Claude's own recommendation.

1. **Language Go 1.26**, the brief's language at the installed version.
2. **Name `blue-green-deploy-lab`**, descriptive, no number code.
3. **Claude writes all code**, as in the earlier briefs; Darshan learns from the walkthrough.
4. **Inspired by the reference repo** `DarshanGupta17/blue-green-deployment`: the visualiser and the nginx config were rewritten from scratch in December 2026. The Python backend is not ported: the brief replaces code upload with the release manifest.
5. **Reuse from `auto-scaling-lab`** (Darshan's own sibling project, same machine): the Dockerfile shape (shared build stage, `FROM scratch` targets, `healthcheck` subcommand), the Docker SDK client options, the nginx exec/reload/restore pattern. Copied, not imported, so this repo still shares nothing at runtime.
6. **One host port, 8007**, for nginx. The controller listens on `:8080` inside the Docker network only and has no host port. That is how this repo reads "the controller binds to `127.0.0.1` only": nothing it serves is reachable from outside this machine. Every published port binds `127.0.0.1`.
7. **Image built by compose, not by the controller.** The brief says "build the app image if missing". A controller that builds only when missing would keep a stale image after a code change, so `make up` always builds `bg-app:latest` and the controller just checks it exists.
8. **Version number = deployment counter `seq`**, committed only after a successful switch. It appears in the instance id (`inst-green-002`). The card's `v<version>` shows the manifest's `version` string, because that is what the client sees in `/api/data`.
9. **Monitor runs after `completed`.** The deploy releases the lock at `completed` so the progress bar finishes, while the Watching pill counts down. Click flow 4 (a broken deploy during the monitor) and 5 (rollback after it) need deploys and rollbacks to be allowed during the monitor.
10. **One standby at most.** A successful deploy during the monitor terminates the existing standby first. The brief does not say; this keeps rollback unambiguous.
11. **One failed probe during the monitor triggers the auto-rollback**, as the brief words it.
12. **Rollback probes the standby once** and refuses (409) if it is not healthy.
13. **Rollback emits no stage events**: the brief's progress bar covers deploy stages only. Rollback shows in the log and the status line.
14. **Shared log token** is 32 random bytes (hex) made at controller start, passed to each instance as `LOG_TOKEN`, sent as `X-Log-Token`.
15. **WebSocket library `github.com/coder/websocket`**: Go's standard library has none.
16. **CodeMirror and fonts vendored** into `viz/vendor/` so the page works offline.
17. **The app image has no Docker `HEALTHCHECK`**: the controller's probes are the health checks, and a Docker check would mark a "Failing health" container unhealthy in two places.
18. **Reviews grouped**: each ticket's diff gets a spec and a standards review, but one reviewer agent may cover several tickets' diffs, reporting per ticket.
