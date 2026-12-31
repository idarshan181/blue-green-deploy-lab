# Blue-green deploy lab

Brief 07 from my System Design Build Plan ([docs/BRIEF.md](docs/BRIEF.md)). Language: Go.

There is a short video of this lab at [idarshan18.com/work](https://www.idarshan18.com/work). [docs/HOW-IT-WORKS.md](docs/HOW-IT-WORKS.md) explains the idea and the code.

## What this shows

A client asks for `/api/data` every 2.5 s and gets "v1, blue". You edit the release manifest and click Deploy: the controller starts a green container, health-checks it (up to three tries, the first 200 passes), then rewrites nginx's upstream and reloads nginx, so traffic moves with no failed request. Blue stays on as a standby for 30 s so Rollback is one click; if the live instance fails a probe during that window the controller rolls back by itself. The rule to take away: traffic moves only after the new colour passes its health checks. The failure to inject: pick the "Failing health (500)" preset and Deploy. Three health checks fail, the green container is removed, nginx is never touched, and the squares stay blue.

## Run

    make up        # builds both images, starts the controller (which starts Blue) and nginx
    open http://localhost:8007   # on WSL: browse to it from Windows
    make test      # fast tests on fakes
    make test-int  # one test against real Docker (builds bg-app:latest first)
    make logs      # follow the controller log
    make dev       # same as up, attached

If Blue fails its health checks at startup, the controller exits, so `make up` fails. The reason is in `make logs`.

## Cleanup

    make down

This stops the controller first, removes every container labelled `bg.role=application`, runs `docker compose down -v` (which removes `bg-net`) and deletes `nginx/conf.d/active-upstream.conf`.

The Docker socket mount in `compose.yaml` is for local development only: it gives the controller full control of the Docker host, so never expose this stack beyond `127.0.0.1`.

## What I learned by breaking it

Not written yet. I fill this in after step 5 of [WALKTHROUGH.md](WALKTHROUGH.md).

## How this was built

I made this lab to learn the topic. I chose it and directed the work. Claude, an AI assistant, wrote the code and the docs. It is inspired by [blue-green-deployment](https://github.com/DarshanGupta17/blue-green-deployment).

The study notes are for me to write, not Claude: "Core rule in my own words" and the predictions in [PLAN.md](PLAN.md), and "What I learned by breaking it" above. Blank ones are still to do.

## Licence

[MIT](LICENSE). The bundled fonts and libraries in `viz/` keep their own licences, next to their files.
