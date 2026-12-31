package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"bluegreenlab/internal/release"
)

type logged struct {
	ID, Method, Path string
	Status, MS       int
}

type fakeLogger struct {
	mu   sync.Mutex
	logs []logged
}

func (f *fakeLogger) Log(id, method, path string, status, ms int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logs = append(f.logs, logged{id, method, path, status, ms})
}

// rig builds a handler on a hand-driven clock; Sleep advances the clock instead of sleeping.
type rig struct {
	h      http.Handler
	now    time.Time
	sleeps []time.Duration
	rand   float64
	log    *fakeLogger
}

func newRig(r release.Release) *rig {
	g := &rig{now: time.Unix(1000, 0), log: &fakeLogger{}}
	start := g.now
	g.h = New(Config{
		Release: r, InstanceID: "inst-green-002", Environment: "green", Started: start,
		Now:    func() time.Time { return g.now },
		Sleep:  func(d time.Duration) { g.sleeps = append(g.sleeps, d); g.now = g.now.Add(d) },
		Rand:   func() float64 { return g.rand },
		Logger: g.log,
	})
	return g
}

func (g *rig) get(path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

// Test 10.
func TestHealthCheckWaitsForStartupDelay(t *testing.T) {
	r := release.Default()
	r.StartupDelayMS, r.HealthStatus = 8000, 500
	g := newRig(r)
	if w := g.get("/health-check"); w.Code != 503 {
		t.Fatalf("before delay: %d", w.Code)
	}
	g.now = g.now.Add(7999 * time.Millisecond)
	if w := g.get("/health-check"); w.Code != 503 {
		t.Fatalf("just before: %d", w.Code)
	}
	g.now = g.now.Add(time.Millisecond)
	w := g.get("/health-check")
	var body map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 500 || body["instance_id"] != "inst-green-002" || body["status"] != float64(500) {
		t.Fatalf("after delay: %d %v", w.Code, body)
	}
}

// Test 11.
func TestAPIData(t *testing.T) {
	r := release.Default()
	r.LatencyMS, r.Version, r.Message = 250, "2.0", "Hello from version 2"
	g := newRig(r)
	w := g.get("/api/data")
	var body map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	want := map[string]string{"message": "Hello from version 2", "version": "2.0", "environment": "green", "instance_id": "inst-green-002"}
	if w.Code != 200 || len(body) != 4 || body["message"] != want["message"] || body["version"] != "2.0" ||
		body["environment"] != "green" || body["instance_id"] != "inst-green-002" {
		t.Fatalf("%d %v", w.Code, body)
	}
	if len(g.sleeps) != 1 || g.sleeps[0] != 250*time.Millisecond {
		t.Fatalf("sleeps %v", g.sleeps)
	}
}

func TestAPIDataErrorRate(t *testing.T) {
	// Failure when Rand() < error_rate: rate 1 always fails, rate 0 never does.
	r := release.Default()
	r.ErrorRate = 1
	g := newRig(r)
	g.rand = 0.999
	w := g.get("/api/data")
	var body map[string]string
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 500 || body["error"] != "simulated failure" || body["version"] != "1.0" || body["environment"] != "green" {
		t.Fatalf("%d %v", w.Code, body)
	}
	r.ErrorRate = 0
	g = newRig(r)
	g.rand = 0
	if w := g.get("/api/data"); w.Code != 200 {
		t.Fatalf("rate 0: %d", w.Code)
	}
}

// Test 12, handler half: every request but /health-check is logged.
func TestRequestsLoggedExceptHealthCheck(t *testing.T) {
	g := newRig(release.Default())
	g.get("/health-check")
	if len(g.log.logs) != 0 {
		t.Fatalf("health-check logged: %v", g.log.logs)
	}
	g.get("/api/data")
	want := logged{"inst-green-002", "GET", "/api/data", 200, 20}
	if len(g.log.logs) != 1 || g.log.logs[0] != want {
		t.Fatalf("%v", g.log.logs)
	}
}

// Test 12, sender half: token header, JSON body, fire and forget.
func TestHTTPLoggerSendsToken(t *testing.T) {
	got := make(chan struct {
		tok  string
		body logged
	}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		got <- struct {
			tok  string
			body logged
		}{r.Header.Get("X-Log-Token"), logged{m["instance_id"].(string), m["method"].(string), m["path"].(string), int(m["status"].(float64)), int(m["ms"].(float64))}}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	NewHTTPLogger(srv.URL, "secret").Log("inst-blue-001", "GET", "/api/data", 200, 12)
	select {
	case g := <-got:
		if g.tok != "secret" || g.body != (logged{"inst-blue-001", "GET", "/api/data", 200, 12}) {
			t.Fatalf("%+v", g)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no log request")
	}
}
