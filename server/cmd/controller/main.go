// Command controller runs blue-green deployments: it starts Blue, serves the API and the
// WebSocket, and moves nginx between colours.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"bluegreenlab/internal/api"
	"bluegreenlab/internal/deploy"
	"bluegreenlab/internal/dockerrt"
	"bluegreenlab/internal/events"
	"bluegreenlab/internal/nginxswitch"
)

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }
func (realClock) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		// scratch has no curl: the Docker HEALTHCHECK runs this subcommand.
		c := http.Client{Timeout: 2 * time.Second}
		resp, err := c.Get("http://127.0.0.1:8080/healthz")
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	image := envOr("APP_IMAGE", "bg-app:latest")
	rt, err := dockerrt.New(image)
	if err != nil {
		return err
	}
	defer rt.Close()
	if !rt.HasImage() {
		return errors.New("image " + image + " missing: run make up")
	}

	// One random secret per controller start; instances send it back as X-Log-Token.
	tok := make([]byte, 32)
	if _, err := rand.Read(tok); err != nil {
		return err
	}
	token := hex.EncodeToString(tok)

	hub := events.New()
	sw := &nginxswitch.Switch{Dir: envOr("UPSTREAM_DIR", "/nginx/conf.d"), Nginx: envOr("NGINX_CONTAINER", "bg-nginx"), Exec: rt}
	ctl := deploy.New(deploy.Config{
		HealthInterval: time.Duration(envInt("HEALTH_INTERVAL_SEC", 3)) * time.Second,
		MaxAttempts:    envInt("HEALTH_MAX_ATTEMPTS", 3),
		MonitorSeconds: envInt("MONITOR_SECONDS", 30),
		LogToken:       token,
		ControllerURL:  envOr("CONTROLLER_URL", "http://controller:8080"),
		Network:        envOr("DOCKER_NETWORK", "bg-net"),
	}, rt, sw, dockerrt.NewHTTPProber(time.Duration(envInt("HEALTH_TIMEOUT_SEC", 3))*time.Second), realClock{}, hub)
	defer ctl.Close()

	// /healthz answers 503 until Blue is live: compose starts nginx only once this is healthy,
	// and by then the upstream file exists.
	var ready atomic.Bool
	apiHandler := api.New(api.Config{Svc: ctl, Hub: hub, LogToken: token, NginxURL: envOr("NGINX_URL", "http://nginx/api/data")})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	mux.Handle("/", apiHandler)
	srv := &http.Server{Addr: ":8080", Handler: mux}
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	if err := ctl.Startup(); err != nil {
		return err
	}
	ready.Store(true)
	log.Print("Initial Blue is live")

	stop, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			ctl.RefreshDockerStatus()
		case <-stop.Done():
			// Instances are left running on purpose: make down removes them.
			shutdown, c := context.WithTimeout(context.Background(), 3*time.Second)
			defer c()
			return srv.Shutdown(shutdown)
		}
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return def
}
