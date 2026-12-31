// Package app is the HTTP handler of one blue or green instance.
package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"bluegreenlab/internal/release"
)

// RequestLogger receives one entry per served request (except /health-check).
type RequestLogger interface {
	Log(instanceID, method, path string, status, ms int)
}

// Config holds everything the handler needs; time, sleep and randomness are injected so tests are exact.
type Config struct {
	Release     release.Release
	InstanceID  string
	Environment string
	Started     time.Time
	Now         func() time.Time
	Sleep       func(time.Duration)
	Rand        func() float64
	Logger      RequestLogger
}

func New(cfg Config) http.Handler {
	mux := http.NewServeMux()
	r := cfg.Release
	mux.HandleFunc("GET /health-check", func(w http.ResponseWriter, _ *http.Request) {
		// Until the startup delay passes the instance is "still booting": 503, whatever the manifest says.
		status := r.HealthStatus
		if cfg.Now().Sub(cfg.Started) < time.Duration(r.StartupDelayMS)*time.Millisecond {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]any{"status": status, "instance_id": cfg.InstanceID})
	})
	mux.HandleFunc("GET /api/data", func(w http.ResponseWriter, _ *http.Request) {
		cfg.Sleep(time.Duration(r.LatencyMS) * time.Millisecond)
		// Rand is in [0,1): rate 0 never fails, rate 1 always does.
		if cfg.Rand() < r.ErrorRate {
			writeJSON(w, 500, map[string]string{"error": "simulated failure", "instance_id": cfg.InstanceID,
				"environment": cfg.Environment, "version": r.Version})
			return
		}
		writeJSON(w, 200, map[string]string{"message": r.Message, "version": r.Version,
			"environment": cfg.Environment, "instance_id": cfg.InstanceID})
	})
	return logging(cfg, mux)
}

// logging reports every request except /health-check: the controller's own probes would drown the log.
func logging(cfg Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/health-check" {
			next.ServeHTTP(w, req)
			return
		}
		start := cfg.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, req)
		cfg.Logger.Log(cfg.InstanceID, req.Method, req.URL.Path, rec.status, int(cfg.Now().Sub(start)/time.Millisecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) { s.status = code; s.ResponseWriter.WriteHeader(code) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// HTTPLogger posts entries to the controller's /internal/log.
type HTTPLogger struct {
	url, token string
	client     *http.Client
}

func NewHTTPLogger(controllerURL, token string) *HTTPLogger {
	return &HTTPLogger{url: controllerURL + "/internal/log", token: token, client: &http.Client{Timeout: 2 * time.Second}}
}

// Log is fire-and-forget: a goroutine, a 2 s timeout, errors ignored, so a slow or absent
// controller never slows a response down.
func (l *HTTPLogger) Log(instanceID, method, path string, status, ms int) {
	body, _ := json.Marshal(map[string]any{"instance_id": instanceID, "method": method, "path": path, "status": status, "ms": ms})
	go func() {
		req, err := http.NewRequest("POST", l.url, bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Log-Token", l.token)
		if resp, err := l.client.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
}
