package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"bluegreenlab/internal/deploy"
	"bluegreenlab/internal/events"
	"bluegreenlab/internal/release"
)

// fakeSvc scripts the controller: each method returns the configured error or a fixed answer.
type fakeSvc struct {
	mu                     sync.Mutex
	deployErr, rollbackErr error
	terminateErr           error
	deployed               []string
	terminated             []string
	logged                 []string // "<id> <method> <path> <status> <ms>"
	state                  deploy.State
}

func (f *fakeSvc) Deploy(raw []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deployed = append(f.deployed, string(raw))
	return "inst-green-002", f.deployErr
}
func (f *fakeSvc) Rollback() (string, error)         { return "inst-blue-001", f.rollbackErr }
func (f *fakeSvc) Restart() (release.Release, error) { return release.Default(), nil }
func (f *fakeSvc) Terminate(id string) (string, error) {
	f.terminated = append(f.terminated, id)
	return id, f.terminateErr
}
func (f *fakeSvc) State() deploy.State { return f.state }
func (f *fakeSvc) RequestLog(id, method, path string, status, ms int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logged = append(f.logged, strings.Join([]string{id, method, path, strconv.Itoa(status), strconv.Itoa(ms)}, " "))
}

func newServer(t *testing.T, svc *fakeSvc, nginxURL string) (*httptest.Server, *events.Hub) {
	t.Helper()
	hub := events.New()
	srv := httptest.NewServer(New(Config{Svc: svc, Hub: hub, LogToken: "secret", NginxURL: nginxURL}))
	t.Cleanup(srv.Close)
	return srv, hub
}

func do(t *testing.T, method, url, body string, hdr map[string]string) (int, map[string]any, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m, resp.Header
}

const goodDeploy = `{"release":{"version":"2.0","message":"m","health_status":200,"startup_delay_ms":0,"latency_ms":0,"error_rate":0}}`

// Test 29.
func TestDeployStatusCodes(t *testing.T) {
	svc := &fakeSvc{}
	srv, _ := newServer(t, svc, "")

	code, body, _ := do(t, "POST", srv.URL+"/api/deploy", goodDeploy, nil)
	if code != 202 || body["instance_id"] != "inst-green-002" {
		t.Fatalf("%d %v", code, body)
	}
	if !strings.Contains(svc.deployed[0], `"version":"2.0"`) || strings.Contains(svc.deployed[0], `"release"`) {
		t.Fatalf("service must get the bare manifest: %s", svc.deployed[0])
	}

	svc.deployErr = &release.FieldError{Field: "version", Reason: "must be 1 to 16 characters"}
	code, body, _ = do(t, "POST", srv.URL+"/api/deploy", goodDeploy, nil)
	if code != 400 || body["field"] != "version" || body["reason"] != "must be 1 to 16 characters" || body["error"] == "" || body["error"] == nil {
		t.Fatalf("%d %v", code, body)
	}

	svc.deployErr = &deploy.ConflictError{Msg: "Deployment already in progress"}
	code, body, _ = do(t, "POST", srv.URL+"/api/deploy", goodDeploy, nil)
	if code != 409 || body["error"] != "Deployment already in progress" {
		t.Fatalf("%d %v", code, body)
	}

	svc.deployErr = errors.New("docker exploded")
	if code, _, _ = do(t, "POST", srv.URL+"/api/deploy", goodDeploy, nil); code != 500 {
		t.Fatalf("%d", code)
	}

	for _, bad := range []string{`not json`, `{}`, `{"release":null}`} {
		code, body, _ = do(t, "POST", srv.URL+"/api/deploy", bad, nil)
		if code != 400 || body["field"] != "release" {
			t.Fatalf("%q: %d %v", bad, code, body)
		}
	}
}

// Test 31.
func TestRollbackAndTerminateCodes(t *testing.T) {
	svc := &fakeSvc{rollbackErr: &deploy.ConflictError{Msg: "No standby to roll back to"}}
	srv, _ := newServer(t, svc, "")

	code, body, _ := do(t, "POST", srv.URL+"/api/rollback", "", nil)
	if code != 409 || body["error"] != "No standby to roll back to" {
		t.Fatalf("%d %v", code, body)
	}
	svc.rollbackErr = nil
	if code, body, _ = do(t, "POST", srv.URL+"/api/rollback", "", nil); code != 200 || body["instance_id"] != "inst-blue-001" {
		t.Fatalf("%d %v", code, body)
	}

	svc.terminateErr = &deploy.ConflictError{Msg: "Cannot terminate the only healthy production instance"}
	code, body, _ = do(t, "POST", srv.URL+"/api/terminate", `{"instance_id":"inst-blue-001"}`, nil)
	if code != 409 || body["error"] != "Cannot terminate the only healthy production instance" {
		t.Fatalf("%d %v", code, body)
	}
	svc.terminateErr = deploy.ErrNotFound
	if code, _, _ = do(t, "POST", srv.URL+"/api/terminate", `{"instance_id":"nope"}`, nil); code != 404 {
		t.Fatalf("%d", code)
	}
	svc.terminateErr = nil
	if code, body, _ = do(t, "POST", srv.URL+"/api/terminate", `{"instance_id":"inst-blue-001"}`, nil); code != 200 || body["instance_id"] != "inst-blue-001" {
		t.Fatalf("%d %v", code, body)
	}
	if code, _, _ = do(t, "POST", srv.URL+"/api/terminate", `garbage`, nil); code != 400 {
		t.Fatalf("%d", code)
	}
}

func TestStateRestartAndDefaultRelease(t *testing.T) {
	svc := &fakeSvc{state: deploy.State{Instances: []deploy.Instance{}, Logs: []events.Entry{}}}
	srv, _ := newServer(t, svc, "")
	code, body, _ := do(t, "GET", srv.URL+"/api/state", "", nil)
	if code != 200 || body["active_instance_id"] != nil || body["busy"] != "" {
		t.Fatalf("%d %v", code, body)
	}
	if _, ok := body["standby_instance_id"]; !ok {
		t.Fatal("standby_instance_id must be present as null")
	}
	code, body, _ = do(t, "GET", srv.URL+"/api/default-release", "", nil)
	if code != 200 || body["version"] != "1.0" || body["health_status"] != float64(200) {
		t.Fatalf("%d %v", code, body)
	}
	code, body, _ = do(t, "POST", srv.URL+"/api/restart", "", nil)
	if rel, _ := body["release"].(map[string]any); code != 200 || rel["version"] != "1.0" {
		t.Fatalf("%d %v", code, body)
	}
}

// Test 30.
func TestInternalLogNeedsToken(t *testing.T) {
	svc := &fakeSvc{}
	srv, _ := newServer(t, svc, "")
	const entry = `{"instance_id":"inst-blue-001","method":"GET","path":"/api/data","status":200,"ms":12}`

	for _, hdr := range []map[string]string{nil, {"X-Log-Token": "wrong"}} {
		code, body, _ := do(t, "POST", srv.URL+"/internal/log", entry, hdr)
		if code != 401 || body["error"] != "invalid log token" || len(svc.logged) != 0 {
			t.Fatalf("%d %v %v", code, body, svc.logged)
		}
	}
	code, _, _ := do(t, "POST", srv.URL+"/internal/log", entry, map[string]string{"X-Log-Token": "secret"})
	if code != 204 || len(svc.logged) != 1 || svc.logged[0] != "inst-blue-001 GET /api/data 200 12" {
		t.Fatalf("%d %v", code, svc.logged)
	}
	if code, _, _ := do(t, "POST", srv.URL+"/internal/log", "garbage", map[string]string{"X-Log-Token": "secret"}); code != 400 {
		t.Fatalf("%d", code)
	}
}

// Test 32.
func TestClientRelay(t *testing.T) {
	nginx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(15 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(500)
		w.Write([]byte(`{"error":"simulated failure"}`))
	}))
	srv, _ := newServer(t, &fakeSvc{}, nginx.URL)
	code, body, hdr := do(t, "GET", srv.URL+"/client/api/data", "", nil)
	ms, err := strconv.Atoi(hdr.Get("X-Latency-Ms"))
	if code != 500 || body["error"] != "simulated failure" || err != nil || ms < 15 {
		t.Fatalf("%d %v %v ms=%q", code, body, hdr, hdr.Get("X-Latency-Ms"))
	}

	nginx.Close() // nginx unreachable
	code, body, _ = do(t, "GET", srv.URL+"/client/api/data", "", nil)
	if code != 502 || body["error"] == nil {
		t.Fatalf("%d %v", code, body)
	}
}

func readJSON(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, b, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Test 33.
func TestWebSocket(t *testing.T) {
	svc := &fakeSvc{state: deploy.State{Instances: []deploy.Instance{}, Logs: []events.Entry{}}}
	srv, hub := newServer(t, svc, "")
	ctx := context.Background()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()

	if m := readJSON(t, c); m["type"] != "state" || m["state"] == nil {
		t.Fatalf("%v", m)
	}
	hub.Log(events.Entry{Timestamp: time.Unix(1, 0), Level: "info", Message: "hello", InstanceID: "inst-blue-001"})
	m := readJSON(t, c)
	if e, _ := m["entry"].(map[string]any); m["type"] != "log" || e["message"] != "hello" || e["instance_id"] != "inst-blue-001" || e["level"] != "info" {
		t.Fatalf("%v", m)
	}
	hub.Stage("health", "Checking", "info")
	if m := readJSON(t, c); m["type"] != "stage" || m["stage"] != "health" || m["message"] != "Checking" || m["level"] != "info" {
		t.Fatalf("%v", m)
	}
	// A burst of changes collapses into one state frame (at most one per 100 ms).
	for i := 0; i < 50; i++ {
		hub.State()
	}
	if m := readJSON(t, c); m["type"] != "state" {
		t.Fatalf("%v", m)
	}
	rctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	if _, b, err := c.Read(rctx); err == nil {
		t.Fatalf("second state frame in the same burst: %s", b)
	}
}

// CSRF: a cross-site browser POST is refused, a same-origin one and plain curl are not.
func TestCrossSitePostRefused(t *testing.T) {
	srv, _ := newServer(t, &fakeSvc{}, "")
	if code, _, _ := do(t, "POST", srv.URL+"/api/restart", "", map[string]string{"Sec-Fetch-Site": "cross-site", "Content-Type": "text/plain"}); code != 403 {
		t.Fatalf("cross-site: %d", code)
	}
	for _, h := range []map[string]string{{"Sec-Fetch-Site": "same-origin"}, nil} {
		if code, _, _ := do(t, "POST", srv.URL+"/api/restart", "", h); code == 403 {
			t.Fatalf("%v refused", h)
		}
	}
}

// The default origin check is on: a WebSocket from another origin is refused.
func TestWebSocketForeignOriginRefused(t *testing.T) {
	srv, _ := newServer(t, &fakeSvc{state: deploy.State{Instances: []deploy.Instance{}, Logs: []events.Entry{}}}, "")
	_, resp, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws",
		&websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"http://evil.example"}}})
	if err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("%v %v", resp, err)
	}
}
