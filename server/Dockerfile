# One build stage compiles both binaries; each runtime target is a static binary on scratch.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/app \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/controller ./cmd/controller

# The instance image (bg-app:latest). No HEALTHCHECK: the controller's probes are the health checks.
FROM scratch AS app
COPY --from=build /out/app /app
EXPOSE 8000
ENTRYPOINT ["/app"]

FROM scratch AS controller
COPY --from=build /out/controller /controller
EXPOSE 8080
# No curl in scratch: the binary checks its own /healthz.
HEALTHCHECK --interval=2s --timeout=3s --retries=30 CMD ["/controller", "healthcheck"]
ENTRYPOINT ["/controller"]
