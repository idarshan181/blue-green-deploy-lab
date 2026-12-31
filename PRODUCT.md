# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

Primary: Darshan, a software engineer learning system design by building and breaking each mechanism. He uses this page alone, at a desk, to run the walkthrough in `docs/BRIEF.md`: turn Auto on, deploy a new release, watch traffic move to the new colour with no failed request, roll back, then deploy a broken release and watch it never get traffic. He fills in the predictions table in `PLAN.md` as he goes.

Secondary, later: engineers who see the lab in a demo video or a portfolio link. They have not read the brief and must understand what happened from the screen alone.

## Product Purpose

A local lab that makes blue-green deployment visible with real Docker containers. A controller starts a new app container in the idle colour, health-checks it, and only then rewrites the nginx upstream and reloads nginx so traffic moves to it; the old colour stays as a standby for a 30 s monitor window, ready for rollback. Success: after one run the viewer can explain why no request failed during the switch, why a broken release never received traffic, and what rollback restores.

## Positioning

Every instance on the page is a real container the controller created through the Docker API, every request goes through a real nginx upstream that is rewritten and reloaded on each switch, and every health check is a real HTTP probe. Nothing on the page is simulated or pre-animated. The release is a JSON manifest, not uploaded code, so the page can deploy without running anything from the browser.

## Operating Context

- Runs at `http://localhost:8007`; nginx serves `viz/`, proxies `/api/`, `/client/`, `/internal/` and `/ws` to the controller, and `/api/data` to the colour serving traffic. One `make up`, cleanup with `make down`.
- Live data arrives over one WebSocket (`/ws`): `state` on connect and on change, `log` lines, and `stage` events for each deploy step. No polling.
- Used alongside `docs/BRIEF.md`, `PLAN.md` (predictions table), `WALKTHROUGH.md`, and the terminal (`docker ps`, `make logs`).
- Sessions are minutes long: a healthy deploy takes about 1 s, a failing one about 6 s of health checks, and the monitor window lasts 30 s. With Auto on, a request goes out every 2.5 s, so the page is watched more than clicked.
- Failure injection also happens outside the page (`docker stop` of the active container during the monitor, `docker stop bg-nginx`); the page must show the result.

## Capabilities and Constraints

- Every control in the brief's "Screen" section stays, under our own labels: title "Blue-green lab"; the stage progress bar and the "Watching 30s" countdown; Next release editor with the "Not live" badge, preset chips "Version 2 greeting", "Failing health (500)", "8 s warm-up", "20% request errors", buttons "Reset", "Rollback", "Restart", "Deploy" and the status line; Containers cards (id, colour, health, phase, traffic, `v<version> · <docker status> · <N> req · <time>`, "Logs", "End"); Event log with the "Every instance" filter; Test client (connection badge Ready / Requesting / Connected / Degraded / Error, the Blue–Green route with its dot, Answered by, Release, Line, Status, Took, "Send one request", "Every 2.5 s", the last response JSON, the last 30 responses as squares). Inline confirm rows ("Roll traffic back to <id>? Confirm / Cancel"). The click flow 1–7 in the brief and `tests/clickflow.mjs` must keep passing.
- Phone order: Test client, Next release, Containers, Event log.
- The API contract in `PLAN.md` does not change.
- Plain HTML, CSS and JavaScript in `viz/`, served by nginx. No build step, no framework, no CDN, no fonts or assets fetched from another origin at runtime (CodeMirror 5 and fonts are vendored in `viz/vendor/`).
- Briefs' visualiser rules: works on a laptop and in one column under 600 px; text at least 14 px; key numbers 28 px or larger; every state change animates for 300–600 ms; `prefers-reduced-motion` respected.
- Terms used on screen: release, manifest, instance, blue, green, active, standby, health check, switch, rollback, monitor, traffic.

## Evidence on Hand

- Live data only: instances, health checks, stage events, logs and responses come from the running stack. Default release: version `1.0`, message "Hello from version 1", health 200, latency 20 ms.
- No users, testimonials or metrics exist; none may be invented.

## Product Principles

1. **Zero downtime is the headline.** The response stream (the last 30 squares, blue or green, never red during a good deploy or a rollback) is the first thing the screen proves; everything else explains it.
2. **Traffic moves only after proof.** The switch happens after health checks pass, and the screen shows that order: stages, then the route moving.
3. **A broken release is a success story too.** A failed deploy that never reaches traffic is shown as clearly as a good one.
4. **Every step is real.** Show only what the controller, nginx and the containers actually did; never fake or pre-animate a switch.
5. **Every change has a cause on screen.** Each new, switched or removed instance is traceable to a log line or stage that says why.
