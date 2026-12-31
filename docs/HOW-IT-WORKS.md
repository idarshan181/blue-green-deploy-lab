# Blue-Green Deploy Lab: how it works

**Start here:** run `make up`, open http://localhost:8007, turn **Every 2.5 s** on, and keep this doc beside it. Every section below matches something you can click or break.

Words in *italics* the first time are in the [Glossary](#glossary) at the bottom.

---

## 1. The whole thing in 30 seconds

You want to ship a new version without one failed request.

So you never touch the version that is serving users. You start the new one **next to it**, in the other colour. You check it is healthy. Only then do you flip one switch that sends all traffic to the new colour. The old colour stays running for a while, so flipping back is one more switch.

That is *blue-green deployment*. The hard parts are not the containers. They are:

1. **When** to flip: only after proof (health checks pass).
2. **How** to flip: atomically, so no request lands on a half-made config.
3. **What** to keep: the old colour, warm, for a fast *rollback*.

Picture used across the screen: a metro map.

- **nginx is the interchange.** Every request passes through it.
- **Blue and Green are two lines.** The line carrying passengers is **PROGRAM · ON AIR**. The other is **PREVIEW**.
- **The amber dot is the traffic.** It sits at the PROGRAM end. On a switch it travels through the interchange, and a **TAKE** flag shows there.
- **The service line** (last 30 responses) is the proof. Blue and green stops only, no red diamond, means zero downtime.

---

## 2. What we built

### The pieces

| Piece | Where | Job |
|---|---|---|
| Visualiser | `viz/` (plain HTML, CSS, JS) | Route map, service line, instances, logs, release editor |
| Controller | `server/cmd/controller` | HTTP + WebSocket API, starts and removes containers, drives nginx |
| Core | `server/internal/deploy` → `Controller` | Every deploy rule lives here, nowhere else |
| App instance | `server/cmd/app` + `internal/app` | The thing being deployed: one image `bg-app:latest`, behaviour set by a JSON *manifest* |
| Traffic switch | `nginx:1.27-alpine` + `internal/nginxswitch` | Sends `/api/data` to whichever colour is live |
| Docker adapter | `internal/dockerrt` | Create, remove, inspect containers through the Docker API |

### Ports (bound to 127.0.0.1 only)

- **8007**: nginx. Serves the page, proxies the controller, and routes app traffic.
- The controller has **no host port**. It listens on `:8080` inside the Docker network only.
- App instances have no host port either. Only nginx and the controller can reach them.

### Why the core looks the way it does

`deploy.Controller` is a *deep module*: a few public calls, all the rules inside.

1. `Startup()` and `Restart()`
2. `Deploy(manifest)`
3. `Rollback()`
4. `Terminate(id)`
5. `State()` for the page

It never talks to Docker, nginx, HTTP or the real clock. It talks to four *seams* ([deploy.go:22-44](../server/internal/deploy/deploy.go#L22-L44)):

| Seam | Question it answers | Real adapter | Fake (tests) |
|---|---|---|---|
| `Runtime` | start / remove / inspect a container | `dockerrt` (Docker SDK) | a map |
| `Switch` | point traffic at a container | `nginxswitch` (file + reload) | records the targets |
| `Prober` | what does `/health-check` answer? | `net/http` GET | scripted status list |
| `Clock` | what time is it, wait N seconds | `time` | stepped by hand |

**Payoff:** the whole state machine is tested in milliseconds on fakes: a "3 health checks, 3 s apart" test never sleeps. 47 test functions in total; the Docker one (`dockerrt_integration_test.go`) runs against the real engine with `make test-int`.

### How we built it, step by step

| Ticket | What | Commit |
|---|---|---|
| T0 | Scaffold, `make up` healthy | `cae7531` |
| T1 | Release manifest and validation | `20d94ad` |
| T2 | App instance | `c19c2de` |
| T3 | Deploy state machine on fakes | `e378d79` |
| T4 | Rollback, terminate, restart, monitor | `b68fc86` |
| T5 | nginx switch and Docker adapters | `0e3637c` |
| T6 | HTTP API, WebSocket, relay, log ingestion | `0988ff7` |
| T7 | Wiring, real stack | `cd3b2db` |
| T8 | Visualiser | `4be8acc` |

---

## 3. The release is data, not code

The editor holds a JSON *manifest*, not code:

```json
{
  "version": "1.0",
  "message": "Hello from version 1",
  "health_status": 200,
  "startup_delay_ms": 0,
  "latency_ms": 20,
  "error_rate": 0
}
```

Every instance runs the **same** prebuilt image. The manifest goes in as the env var `RELEASE_JSON` and decides how the instance behaves ([app.go:33-52](../server/internal/app/app.go#L33-L52)):

- `GET /health-check` answers `503` until `startup_delay_ms` has passed, then `health_status`.
- `GET /api/data` waits `latency_ms`, then fails with `500` at `error_rate`, else answers `{message, version, environment, instance_id}`.

**Why not upload code?** The reference demo let the browser send code into a container while the controller held the Docker socket. Anyone who reached the page could run anything. A manifest can only choose numbers inside checked limits ([release.go:41](../server/internal/release/release.go#L41)): `version` ≤ 16 chars, `health_status` 200–599, `startup_delay_ms` ≤ 20000, `latency_ms` ≤ 5000, `error_rate` 0–1, unknown fields rejected. The deploy behaviour you learn from is the same.

The four preset chips are just manifests:

| Chip | What it changes | What it teaches |
|---|---|---|
| **Version 2 greeting** | `version` 2.0, new message | The happy path |
| **Failing health (500)** | `health_status` 500 | Health checks stop a bad release |
| **8 s warm-up** | `startup_delay_ms` 8000 | Your health window must fit your boot time |
| **20% request errors** | `error_rate` 0.2 | A health check only proves what it checks |

---

## 4. One Deploy, end to end

Click **Deploy**. The top bar fills through the *stages*. Each one is a `stage` event on the WebSocket, sent by [deploy.go:403-451](../server/internal/deploy/deploy.go#L403-L451).

| # | Stage | What really happens |
|---|---|---|
| 1 | `validating` | `release.Parse`. Bad field → stage `failed`, HTTP 400 with the field and reason. Nothing else changes. |
| 2 | `creating` | Colour = the opposite of the live one ([`nextColour`](../server/internal/deploy/deploy.go#L353)). The controller starts `bg-inst-green-002`. The HTTP call returns **202** here; the rest runs in the background. |
| 3 | `health` | Up to 3 GETs of `/health-check`, 3 s apart, no wait after the last ([`healthy`](../server/internal/deploy/deploy.go#L310)). **Only 200 passes.** Each attempt is a log line. |
| 4 | `switching` | `Switch.Point(candidate)`: rewrite the nginx upstream and reload (section 5). |
| 5 | `monitoring` | Old colour becomes **standby**, new one **active**. The 30 s monitor starts (section 7). |
| 6 | `completed` | "Deployment completed: inst-green-002 is live". The lock is released; the monitor keeps running. |

On screen, in order: stages fill the bar, a Green row appears (`provisioning`, then `active`), the dot slides through nginx, TAKE flashes, new stops turn green, the Watching clock starts at 30s.

**The rule to remember:** traffic moves at stage 4, and only stage 3 can let you get there. That is principle "traffic moves only after proof".

### One thing at a time

Deploy, rollback, restart and terminate share one *operation lock* ([`acquire`](../server/internal/deploy/deploy.go#L142)). A second deploy gets **409 "Deployment already in progress"**. The lock is a buffered channel of size 1, so a click can *try* it and fail fast, while the monitor can *wait* for it.

### Numbers never skip

The id is `inst-<colour>-<seq+1>`, but `seq` is only written after a successful switch ([`commit`](../server/internal/deploy/deploy.go#L455)). A failed `002` is removed, and the next try is `002` again.

---

## 5. The switch: how nginx flips without dropping a request

This is the zero-downtime trick. It lives in [nginxswitch.go:41-97](../server/internal/nginxswitch/nginxswitch.go#L41-L97).

nginx reads one tiny file:

```nginx
upstream application { server bg-inst-green-002:8000; }
```

To switch, the controller:

1. Reads the old file (so it can put it back).
2. Writes the new content to a **temp file in the same directory**, then **renames** it over `active-upstream.conf`. A rename is *atomic*: nginx sees the whole old file or the whole new file, never half.
3. Runs `nginx -t` (check the config, load nothing).
4. Runs `nginx -s reload` (both through `docker exec`).
5. If 3 or 4 fails: put the old file back, reload again, report the error. Traffic did not move.

**Why reload drops nothing:** on reload, the nginx master starts new workers with the new config. Old workers stop taking new connections but finish the requests they hold. So a request in flight during the switch completes on Blue, and the next one goes to Green.

**Why a directory mount, not a file mount:** Docker bind-mounts a single file by its *inode*. A rename creates a new inode, so a single-file mount keeps showing nginx the old file forever. This repo mounts the directory `./nginx/conf.d`, which always shows the current file. (Same trap bites `nginx/nginx.conf`, which *is* a single-file mount: edit it on a running stack and you need `docker compose up -d --force-recreate nginx`.)

**Why the client relay has keep-alives off** ([api.go:49](../server/internal/api/api.go#L49)): **Send one request** calls `/client/api/data` on the controller, which calls nginx. A pooled connection can be closed by a reload under it, and that would show as a red stop that the deploy did not cause. One connection per request removes that noise.

---

## 6. When the release is bad

### Failing health (500)

Click the chip, then **Deploy**. You see three log lines "Health check n/3 for inst-green-00N: 500", a red bar, "Deployment failed: health checks did not pass", and the candidate row fading out. **The dot never moves.** `Switch.Point` was never called, so nginx never heard of the bad container.

A failed deploy that never reached a user is a success story. The service line stays all blue.

### 8 s warm-up: driven on the real stack

| | |
|---|---|
| Prediction from the code | 3 probes at about 0, 3 and 6 s; the app answers 503 until 8 s; so all three fail. |
| What happened | `Health check 1/3 … 503`, `2/3 … 503`, `3/3 … 503`, "Deployment failed: health checks did not pass" after 9.1 s. Blue kept every request. |

The release was fine. **The health window was too short for its boot time.** Options:

- Raise `HEALTH_MAX_ATTEMPTS` or `HEALTH_INTERVAL_SEC` (env, read in [main.go:74-76](../server/cmd/controller/main.go#L74-L76)). Cost: a truly broken release takes longer to reject.
- Make the app boot faster. Usually the real fix.
- In Kubernetes terms: a separate *startup probe* with its own generous window, then a strict *readiness probe*.

### 20% request errors: driven on the real stack

| | |
|---|---|
| Prediction from the code | `health_status` is 200, so every health check passes and the deploy completes. `/api/data` fails 20% of the time. |
| What happened | Deploy completed. 40 client requests: **33 × 200, 7 × 500**. The monitor kept counting down: **no auto-rollback**. |

**A health check proves only what it checks.** Here it checks `/health-check`, not the real endpoint, and it checks one request per second, not the error rate. Real systems close this gap with *metric-based* checks during the monitor window: error rate, latency, from real traffic (see *canary analysis* in brief 14).

---

## 7. Standby, monitor and rollback

After a successful switch the old colour is not deleted. It becomes **standby**: running, healthy, no traffic. **Rollback** is enabled.

### Monitor (the 30s clock)

[ops.go:148-192](../server/internal/deploy/ops.go#L148-L192). Once a second for `MONITOR_SECONDS` (30):

- probe the **active** instance once;
- a failed probe → log "Auto-rollback during monitor" and roll back;
- at zero → "Auto-terminating standby <id>": the standby is removed and the clock disappears.

### Rollback

**Rollback → Confirm** ("Roll traffic back to inst-blue-001?"). [ops.go:26-62](../server/internal/deploy/ops.go#L26-L62):

1. No standby → 409 "No standby to roll back to".
2. Probe the standby **once**. Not 200 → 409, nothing changes. Never hand traffic to a standby that died since the deploy.
3. `Switch.Point(standby)`: the same atomic flip as a deploy.
4. Standby becomes active; the newer instance is removed; the monitor stops.

**Rollback can cut a request off.** The reload itself drops nothing (section 5), but step 4 force-removes the newer container straight after the switch, without waiting for it to finish ([dockerrt.go:90-93](../server/internal/dockerrt/dockerrt.go#L90-L93)). A request still running there gets a 502. A deploy does not have this problem for the old active, because that one stays up as the standby. Real systems *drain* first: they wait for running requests before they stop the instance.

Rollback is fast because nothing has to start. That is the whole reason to pay for the standby.

### Stop the active container during the monitor: driven on the real stack

`docker stop -t 0` on the live container, then 30 requests 0.2 s apart:

```
502 200 200 200 200 200 200 200 200 200 200 500 200 … 500 500 200 500
```

- **One 502**: nginx forwarded a request to a dead container before the monitor noticed.
- Within about a second the monitor's probe failed and it rolled back on its own. "Rollback completed".
- **The later 500s are a lesson too.** The standby it rolled back to was the *flaky* release from the run before. Rollback restores **whatever the standby is**, and its one health check passed. "Rolled back" does not mean "good".

How to shrink the one red stop: nginx *passive health checks* (`max_fails`, `proxy_next_upstream` to a second server), or probing faster than once a second. Both need more than one server in the upstream, which this lab does not have.

### End and Restart

- **End** on a row → Confirm ("End inst-blue-001?"): removes that instance. Refused for the only healthy instance carrying traffic: "Cannot terminate the only healthy production instance" ([ops.go:68](../server/internal/deploy/ops.go#L68)). Ending the standby also stops the monitor: nothing left to roll back to.
- **Restart**: removes every container labelled `bg.role=application`, resets the counters, starts `inst-blue-001` again ([ops.go:103](../server/internal/deploy/ops.go#L103)).

### One standby at most

Deploy again while the clock runs: the existing standby is removed first ("Replacing standby …"), the current active becomes the new standby. Two standbys would make "roll back to what?" ambiguous.

---

## 8. Other break-its

| Break | What happened on the real stack | Why |
|---|---|---|
| `POST /internal/log` with curl, no token | **401** | Instances get a random 32-byte token at start (`X-Log-Token`), compared in constant time ([api.go:159](../server/internal/api/api.go#L159)). |
| `docker stop bg-nginx`, then a request | Connection refused on 8007: page, API and app traffic all gone | nginx is the single front door. Blue-green protects you from a bad *release*, not from losing the *switch*. |
| `docker start bg-nginx` | 200 again within 2 s, same colour as before | nginx re-reads `active-upstream.conf` at start; the file on disk is the source of truth. |

---

## 9. The options, and what each one trades

### Deployment strategies

| Strategy | How | Pays | Gets | Pick when |
|---|---|---|---|---|
| **Recreate** | Stop old, start new | Downtime during the gap | Simplest, one copy of everything | Dev, batch jobs, nobody waiting |
| **Rolling** | Replace instances a few at a time | Old and new serve **together** for a while; rollback is another slow roll | No extra capacity | Many identical instances, backward-compatible changes |
| **Blue-green** (this lab) | Full new copy, one atomic switch | **2× capacity** during the window; data changes must suit both versions | Instant switch, instant rollback, test the new copy before users see it | You need a clean cut and a fast way back |
| **Canary** | Send 1–5% to the new version, grow if metrics are good | Routing by percentage, metrics, patience | Bad release hits few users; decisions from real traffic | High traffic, real metrics to judge by (brief 14) |

Blue-green and canary combine: a blue-green pair where the switch moves 5%, then 50%, then 100%.

### Ways to flip the switch

| Switch | How | Trade-off |
|---|---|---|
| **Reverse proxy config + reload** (this lab) | Rewrite upstream, `nginx -s reload` | Instant and graceful. The proxy is a single point you must keep alive. |
| **Load balancer target group** | Point the listener at the other group (AWS ALB) | Managed and graceful; tied to the cloud's API. |
| **Kubernetes Service selector** | Change `version: blue` to `version: green` on the Service | Built in; connection draining depends on endpoints propagating. |
| **DNS** | Change the record to the other IP | No proxy needed. **Slow and leaky**: clients and resolvers cache past the TTL, so old traffic trickles for minutes. |

### Health checks

| Choice | This lab | Trade-off |
|---|---|---|
| What is checked | `/health-check` status only | Cheap and clear; misses a flaky `/api/data` (section 6). |
| How many tries | 3, 3 s apart | Longer window accepts slow boots, delays rejecting broken ones. |
| What passes | 200 only | Strict: a 204 or a redirect fails. |
| During the monitor | 1 failed probe → rollback | Fast reaction; one network blip rolls back a good release. Real systems need N failures in a row. |

### How long to keep the standby

Longer = more time to catch a slow-burning bug with an instant way back, but 2× resources for longer. 30 s here so you can watch it; real systems keep it minutes to hours.

---

## 10. Where you'd see this for real

- **AWS CodeDeploy** blue/green for ECS and EC2: two target groups behind an ALB, shift traffic, keep the original task set for a set time, then terminate it.
- **Argo Rollouts** `blueGreen` strategy on Kubernetes: an `activeService` and a `previewService` (the same PROGRAM / PREVIEW idea), optional manual promotion, and `scaleDownDelaySeconds` before the old ReplicaSet goes away (default 30 s, like the monitor here).
- **Azure App Service deployment slots**: deploy to a staging slot, warm it, *swap*.
- **Cloud Foundry**: map the production route to the green app, unmap it from blue.
- **Plain nginx or HAProxy** in front of two pools: exactly this lab, with a script instead of a controller.

### In a design interview

Say the three parts: **prove** (health checks, ideally on real metrics), **flip atomically** (proxy, LB, or selector, never DNS if you need speed), **keep the way back warm** (standby for a window). Then name the catch: **the database**. Both colours share it, so every schema change must work with old *and* new code at the same time (*expand / contract* migrations).

---

## 11. Limits of this lab (good talking points)

- **One instance per colour.** Real pools have many; the switch moves a whole pool.
- **Stateless app.** No database, no sessions. The hardest real problem (shared data and schema changes) is out of scope.
- **nginx is a single point of failure** (section 8). Real setups run several proxies or a managed load balancer.
- **Health = one endpoint's status code.** No error-rate or latency checks, so Flaky passes (section 6).
- **One failed probe rolls back.** Simple to watch, too twitchy for production.
- **Long-lived connections** (WebSockets, streams) are not tested. A reload lets old workers finish, but a long stream stays on the old colour until it closes.
- **State lives in memory.** Restart the controller and it forgets everything; `Restart` rebuilds from scratch.
- **Docker socket mounted into the controller.** Fine for local dev; on a shared host that is root access.

---

## 12. API cheat sheet

| Method | Path | Notes |
|---|---|---|
| GET | `/api/state` | Instances, active and standby ids, busy flags, `rollback_available`, `monitor_remaining`, last status, last 120 log lines |
| GET | `/api/default-release` | The default manifest |
| POST | `/api/deploy` | `{"release": {...}}` → 202 `{instance_id}`; 400 `{error, field, reason}`; 409 busy |
| POST | `/api/rollback` | 200 `{instance_id}`; 409 when there is no healthy standby |
| POST | `/api/restart` | 200 `{release}` |
| POST | `/api/terminate` | `{"instance_id"}` → 200; 404 unknown; 409 refused or busy |
| GET | `/client/api/data` | Relays `http://nginx/api/data`, adds `X-Latency-Ms`; 502 when nginx is unreachable |
| POST | `/internal/log` | Instances only, header `X-Log-Token`; 204, or 401 without the token |
| WS | `/ws` | `state` on connect and on change; `log`; `stage {stage, message, level}` |

Browser `POST`s from another site get **403** (`http.NewCrossOriginProtection`, [api.go:71](../server/internal/api/api.go#L71)); a WebSocket from a foreign `Origin` is refused too. curl sends no `Origin`, so it works:

```bash
curl -s -XPOST localhost:8007/api/deploy -H 'Content-Type: application/json' \
  -d '{"release":{"version":"2.0","message":"Hello from version 2","health_status":200,"startup_delay_ms":0,"latency_ms":20,"error_rate":0}}'
curl -s localhost:8007/client/api/data     # answers from the colour on PROGRAM
curl -s -XPOST localhost:8007/api/rollback
```

### Make commands

| Command | Does |
|---|---|
| `make up` | Build `bg-app` and `bg-controller`, start controller + nginx; the controller starts `inst-blue-001` |
| `make down` | Stop everything, remove every `bg.role=application` container, delete the upstream file |
| `make test` | Fast tests on fakes |
| `make test-int` | Docker adapter test against the real engine |
| `make logs` | Follow the controller's log |
| `make dev` | Same as `up`, attached to the logs |
| `make scan` | gitleaks |

Click flow on the real stack (about 4 minutes, 1280 and 390 px): `node tests/clickflow.mjs http://127.0.0.1:8007`.

---

## Glossary

### The idea

- **Blue-green deployment**: run the new version beside the old one, then move all traffic in one switch.
- **Blue / Green**: the two environments. Neither is "production" by name; production is whichever has traffic.
- **Active**: the instance serving traffic. On screen: **PROGRAM · ON AIR**.
- **Standby**: the previous active, kept running without traffic so rollback is instant. Its line shows as **PREVIEW**.
- **Candidate**: the new instance during `creating` and `health`, before it has traffic.
- **TAKE**: broadcast word for cutting to the other camera; here, the moment nginx moved traffic.
- **Rollback**: switch traffic back to the standby.
- **Zero downtime**: no request fails because of the deploy. On screen: no red diamond on the service line.

### The rules

- **Manifest / release**: the JSON that sets an instance's behaviour.
- **Stage**: one step of a deploy, sent as a WebSocket event: validating, creating, health, switching, monitoring, completed, failed.
- **Health check / probe**: an HTTP GET to `/health-check`; only 200 passes.
- **Monitor window**: the 30 s after a switch when the active is probed every second and the standby is kept.
- **Operation lock**: only one deploy, rollback, restart or terminate at a time.

### nginx and networking

- **Upstream**: nginx's name for the backend servers it forwards to.
- **Reload**: `nginx -s reload`. New workers take the new config, old workers finish their requests.
- **Atomic rename**: replacing a file in one step, so a reader never sees a half-written file.
- **Inode**: the filesystem's id for a file. A rename makes a new one, which is why single-file bind mounts go stale.
- **Keep-alive**: reusing one TCP connection for many requests.
- **Passive health check**: the proxy marks a server bad after real requests to it fail.

### Beyond this lab

- **Rolling deployment**: replace instances a few at a time.
- **Canary**: send a small share of traffic to the new version and judge by metrics.
- **Canary analysis / metric-based checks**: compare error rate and latency of new vs old before promoting.
- **Startup / readiness probe**: Kubernetes checks for "has it booted" and "can it take traffic now".
- **Expand / contract migration**: change a schema in steps that old and new code both survive.

### Code design

- **Deep module**: small interface, a lot of behaviour behind it.
- **Seam**: an interface where a real dependency can be swapped for a fake in tests.
- **Fake**: an in-memory stand-in (a map instead of Docker, a hand-stepped clock instead of `time`).

### Stack and tools

- **Go 1.26**: controller and app. **Docker SDK** v28: containers through the Docker API. **`github.com/coder/websocket`**: the WebSocket.
- **nginx 1.27-alpine**: the traffic switch and the page server.
- **Playwright**: drives the click flow in headless Chromium.
- **gitleaks**: secret scan before every push.
