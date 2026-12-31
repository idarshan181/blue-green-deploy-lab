.PHONY: up down test test-int dev logs scan hooks

# Build both images first (bg-app:latest sits under the "build" profile and never runs).
up:
	docker compose --profile build build
	docker compose up -d --wait

# Stop the controller first so it cannot start more, then remove the instances it made:
# compose cannot remove bg-net while they are still attached.
down:
	-docker compose stop controller
	docker ps -aq --filter label=bg.role=application | xargs -r docker rm -f
	docker compose down -v
	rm -f nginx/conf.d/active-upstream.conf

test:
	! grep -n '5432:' compose.yaml  # host port 5432 stays free
	cd server && go test ./...

# Real Docker: needs the app image, so build it first.
test-int:
	docker compose --profile build build app-image
	cd server && go test -tags integration -count=1 ./internal/dockerrt/...

# Everything runs in Docker (the controller reaches instances by container name); attached logs.
dev:
	docker compose --profile build build
	docker compose up

logs:
	docker compose logs -f controller

scan:
	gitleaks detect --no-banner --redact

hooks:
	git config core.hooksPath .githooks
