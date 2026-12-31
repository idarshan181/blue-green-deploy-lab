# 07 — Blue-green deployment with real containers

Read [README.md](README.md) first; it sets the environment, layout, build steps and visualiser rules.

**Detail level: reference repo.** Behaviour below was read from a public demo (Python + FastAPI). Build it from this brief in Go; do not copy the reference code.

**One deliberate change.** The reference lets the browser deploy arbitrary Python code into a container while the controller holds the Docker socket, which means anyone who reaches the page can run code. This rebuild deploys a **release manifest** (JSON) to a fixed, prebuilt Go app image instead. The behaviour is the same: edit, deploy, watch traffic flip, roll back. There is no code execution from the browser.

## What it shows

A client sends requests every 2.5 s and gets "v1, blue". You edit the release, click Deploy, and watch a green container start, pass health checks, and take traffic: the dot on the route slides from Blue to Green and responses change to v2 with no failed request. A broken release fails its health checks and traffic never moves.

## Stack

- Go 1.23. Two binaries: `controller` (HTTP + WebSocket, Docker Go SDK) and `app` (the instance image `bg-app:latest`).
- Docker Desktop; nginx 1.27-alpine as the traffic switch.
- Viz: vanilla HTML/JS; CodeMirror 5 (JSON mode) from cdnjs for the editor.

## Release manifest (what the editor holds)

```json
{
  "version": "1.0",
  "message": "Hello from version 1",
  "health_status": 200,
  "startup_delay_ms": 0,
  "latency_ms": 20,
  "error_rate": 0.0
}
```

Validate on the server: `version` non-empty ≤ 16 chars; `message` ≤ 200 chars; `health_status` 200–599; `startup_delay_ms` 0–20000; `latency_ms` 0–5000; `error_rate` 0–1; unknown fields rejected. The app container reads it from env `RELEASE_JSON`.

## App instance

- `GET /health-check` → the manifest's `health_status` (after `startup_delay_ms` has passed since start; 503 before).
- `GET /api/data` → `{message, version, environment, instance_id}` after `latency_ms`; fails with 500 at `error_rate`.
- Each request (except `/health-check`) POSTs `{instance_id, method, path, status, ms}` to the controller's `/internal/log`, fire-and-forget, 2 s timeout.
- Limits: 128 MB, 0.5 CPU, `no-new-privileges`, label `bg.role=application`.

## Controller state and rules (unit-test the state machine)

Instance record: `instance_id` (`inst-<color>-<NNN>`), `environment` blue|green, `version`, `phase` (provisioning, active, standby, unhealthy, terminating, terminated), `health`, `traffic` bool, `request_count`, `created_at`.

Settings (env): `HEALTH_INTERVAL_SEC=3`, `HEALTH_MAX_ATTEMPTS=3`, `HEALTH_TIMEOUT_SEC=3`, `MONITOR_SECONDS=30`.

**Startup**: build the app image if missing, start `inst-blue-001` with the default manifest, health-check it, point nginx at it. Log "Initial Blue is live".

**Deploy** (one at a time; else "Deployment already in progress"). Emit a WebSocket `stage` event at each step:
1. `validating` — reject an invalid manifest with the field and reason.
2. `creating` — colour = the opposite of the colour now serving traffic; start the container.
3. `health` — up to 3 GETs of `/health-check`, 3 s apart; only 200 passes; no sleep after the last attempt. Log each attempt.
4. Fail → stage `failed`, "Deployment failed: health checks did not pass", remove the new container. nginx untouched.
5. `switching` — rewrite the upstream and reload nginx (below). Old active becomes `standby` with `traffic=false`; new becomes `active`.
6. `monitoring` — for `MONITOR_SECONDS`, probe the active instance every second; on failure, log "Auto-rollback during monitor" and roll back. At zero, terminate the standby ("Auto-terminating standby <id>").
7. `completed`.

Assign the version number only after a successful deploy, so numbers never skip.

**Rollback**: allowed while a standby exists. Health-check the standby, switch nginx to it, mark the current active `terminating` and remove it. Logs "Rollback started", "Rollback completed".

**Terminate** an instance: refuse the only healthy instance serving traffic ("Cannot terminate the only healthy production instance"); clear standby/rollback pointers that reference it.

**Restart**: remove every `bg.role=application` container, reset state and counters, start Blue v1 again.

**nginx switch**: mount the **directory** `./nginx/conf.d` into the nginx container (not a single file; a single-file bind mount keeps the old inode after a rename and nginx never sees the change). Write `upstream application { server <container>:8000; }` to a temp file in that directory, rename it over `active-upstream.conf`, run `nginx -t`, then `nginx -s reload` via Docker exec. On either failure restore the previous file and reload.

## Backend contract

| Method | Path | Notes |
|---|---|---|
| GET | `/api/state` | instances, active and standby ids, busy flags, `rollback_available`, `monitor_remaining`, last status, last 120 log lines |
| GET | `/api/default-release` | the default manifest |
| POST | `/api/deploy` | `{release}` → 202 `{instance_id}`; 400 validation error; 409 busy |
| POST | `/api/rollback` | 200 `{instance_id}`; 409 when unavailable |
| POST | `/api/restart` | 200 `{release}` |
| POST | `/api/terminate` | `{instance_id}`; 409 with reason when refused |
| GET | `/client/api/data` | calls `http://nginx/api/data`, relays body and status, adds `X-Latency-Ms` |
| POST | `/internal/log` | from instances only (check a shared token header set at container start) |
| WS | `/ws` | `state` on connect and on change; `log {timestamp, level, message, instance_id}`; `stage {stage, message, level}` |

## Screen

Title "Blue-Green Deployment". Three columns on desktop (1fr 1.1fr 0.9fr); on phone the order is Client simulator, Release, Instances, Logs.

- **Top bar**: progress bar with the stage label (hidden when idle; width = stage index / 5; green at completed, red at failed; hides 2.2 s after the end) and a "Monitor 30s" countdown pill during monitoring.
- **Release**: JSON editor, "Unsaved" badge when it differs from what is live; preset chips "v2 message", "Broken health (500)", "Slow start (8 s)", "Flaky (20% errors)"; buttons "Reset", "Rollback" (enabled only when available), "Restart" (red), "Deploy" (primary). Status line green or red.
- **Running instances**: one card per instance — id, colour badge, health badge, phase badge, "traffic" badge, `v<version> · <docker status> · <N> req · <time>`; buttons "Logs" (filters the log) and "End" (disabled for the only healthy live instance).
- **Instance logs**: filter select "All instances" + each instance; last 120 lines, coloured by level, auto-scroll. Format `[HH:MM:SS] message · instance` or `[HH:MM:SS] inst GET /api/data - 200 (12ms)`.
- **Client simulator**: connection badge (Ready / Requesting / Connected / Degraded / Error); the route — "Blue" chip, a line with a dot, "Green" chip; fields Instance, Version, Environment, HTTP, Latency; "Send request"; toggle "Auto (2.5 s)"; the last response JSON; a row of the last 30 responses as small squares coloured by environment (red for errors), which is the clearest proof of zero downtime.
- Confirmations for Rollback, Restart and End are inline rows ("Roll traffic back to <id>? Confirm / Cancel").

## Click flow

1. Load → default release in the editor, Blue card, dot on Blue. WS reconnects after 1.5 s on drop.
2. Edit → "Unsaved" appears.
3. "Deploy" → stages fill the bar → a Green card appears (provisioning → active) → the dot slides right in 450 ms → Auto responses turn green → Monitor countdown starts.
4. "Broken health (500)" + Deploy → three failed attempts in the log → red bar, "Deployment failed…" → the Green card disappears; the dot never moves.
5. "Rollback" → confirm → the dot slides back; the newer card is removed.
6. "End" on the standby → confirm → card removed.
7. Monitor reaches 0 → the standby card fades out.

## Walkthrough: check you understand it

Auto on (blue squares) → change the message to "Hello from version 2" → Deploy → stages, Green card, dot slides, squares turn green with no red → Rollback → squares back to blue → "Broken health" deploy → failed attempts, traffic stays blue.

## Run (PowerShell)

```powershell
docker compose up --build -d
Start-Process http://localhost:8081
# cleanup:
docker compose down
docker ps -aq --filter label=bg.role=application | ForEach-Object { docker rm -f $_ }
```

## Acceptance checks

- State-machine tests with a fake Docker and fake nginx: deploy success flips traffic; health failure leaves traffic and removes the instance; rollback restores the previous active; terminate refuses the only live instance; version numbers do not skip after a failure.
- Manifest validation tests for each field limit and unknown fields.
- With Auto running through deploy and rollback, the last 30 squares contain no red.
- `/internal/log` without the token returns 401.
- The controller binds to `127.0.0.1` only; the README states the Docker socket mount is for local dev.
