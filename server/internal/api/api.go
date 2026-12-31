// Package api is the HTTP and WebSocket contract the page uses.
package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"bluegreenlab/internal/deploy"
	"bluegreenlab/internal/events"
	"bluegreenlab/internal/release"
)

// Service is the part of the deploy controller the API needs.
type Service interface {
	Deploy(raw []byte) (string, error)
	Rollback() (string, error)
	Restart() (release.Release, error)
	Terminate(id string) (string, error)
	State() deploy.State
	RequestLog(id, method, path string, status, ms int)
}

// Config wires the API to the controller, the event hub and nginx.
type Config struct {
	Svc      Service
	Hub      *events.Hub
	LogToken string
	NginxURL string // what /client/api/data calls, http://nginx/api/data
}

type server struct {
	Config
	relay *http.Client
}

func New(cfg Config) http.Handler {
	s := &server{Config: cfg, relay: &http.Client{
		Timeout: 15 * time.Second,
		// Keep-alives off: an nginx reload can close a pooled connection under us, which
		// would show as a failed request during a switch.
		Transport: &http.Transport{DisableKeepAlives: true},
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, s.Svc.State()) })
	mux.HandleFunc("GET /api/default-release", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, release.Default()) })
	mux.HandleFunc("POST /api/deploy", s.deploy)
	mux.HandleFunc("POST /api/rollback", func(w http.ResponseWriter, _ *http.Request) {
		id, err := s.Svc.Rollback()
		s.reply(w, err, http.StatusOK, map[string]string{"instance_id": id})
	})
	mux.HandleFunc("POST /api/restart", func(w http.ResponseWriter, _ *http.Request) {
		rel, err := s.Svc.Restart()
		s.reply(w, err, http.StatusOK, map[string]any{"release": rel})
	})
	mux.HandleFunc("POST /api/terminate", s.terminate)
	mux.HandleFunc("GET /client/api/data", s.clientData)
	mux.HandleFunc("POST /internal/log", s.internalLog)
	mux.HandleFunc("GET /ws", s.ws)
	// CSRF: refuse cross-site browser requests (Sec-Fetch-Site / Origin). curl and the instances'
	// /internal/log calls send neither header, so they pass; a text/plain POST from another
	// website open in the user's browser does not.
	return http.NewCrossOriginProtection().Handler(mux)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// reply maps a service error to its HTTP code, or sends ok on success.
func (s *server) reply(w http.ResponseWriter, err error, okCode int, ok any) {
	var fe *release.FieldError
	var ce *deploy.ConflictError
	switch {
	case err == nil:
		writeJSON(w, okCode, ok)
	case errors.As(err, &fe):
		writeJSON(w, 400, map[string]string{"error": fe.Error(), "field": fe.Field, "reason": fe.Reason})
	case errors.As(err, &ce):
		fail(w, 409, ce.Msg)
	case errors.Is(err, deploy.ErrNotFound):
		fail(w, 404, err.Error())
	default:
		fail(w, 500, err.Error())
	}
}

// body reads a small (64 KB at most) JSON request body into v.
func body(w http.ResponseWriter, r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(v)
}

func (s *server) deploy(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Release json.RawMessage `json:"release"`
	}
	if err := body(w, r, &req); err != nil {
		writeJSON(w, 400, map[string]string{"error": "body must be JSON", "field": "release", "reason": "body must be a JSON object with a release"})
		return
	}
	if len(req.Release) == 0 || string(req.Release) == "null" {
		writeJSON(w, 400, map[string]string{"error": "release: required", "field": "release", "reason": "required"})
		return
	}
	id, err := s.Svc.Deploy(req.Release)
	s.reply(w, err, http.StatusAccepted, map[string]string{"instance_id": id})
}

func (s *server) terminate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InstanceID string `json:"instance_id"`
	}
	if err := body(w, r, &req); err != nil {
		fail(w, 400, "body must be JSON with instance_id")
		return
	}
	id, err := s.Svc.Terminate(req.InstanceID)
	s.reply(w, err, http.StatusOK, map[string]string{"instance_id": id})
}

// clientData is the page's "client": it calls nginx like a real user and relays the answer.
func (s *server) clientData(w http.ResponseWriter, _ *http.Request) {
	start := time.Now()
	resp, err := s.relay.Get(s.NginxURL)
	if err != nil {
		fail(w, 502, "cannot reach nginx: "+err.Error())
		return
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		fail(w, 502, "reading nginx response: "+err.Error())
		return
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" { // an empty header would not be the same as none
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("X-Latency-Ms", strconv.FormatInt(time.Since(start).Milliseconds(), 10))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(b)
}

func (s *server) internalLog(w http.ResponseWriter, r *http.Request) {
	// Constant-time compare: the token is a secret shared with the instances.
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Log-Token")), []byte(s.LogToken)) != 1 {
		fail(w, 401, "invalid log token")
		return
	}
	var e struct {
		InstanceID string `json:"instance_id"`
		Method     string `json:"method"`
		Path       string `json:"path"`
		Status     int    `json:"status"`
		MS         int    `json:"ms"`
	}
	if err := body(w, r, &e); err != nil {
		fail(w, 400, "body must be a request log entry")
		return
	}
	s.Svc.RequestLog(e.InstanceID, e.Method, e.Path, e.Status, e.MS)
	w.WriteHeader(http.StatusNoContent)
}

// ws streams server to client only. Subscribing before the first state means nothing that
// happens after that snapshot can be missed.
func (s *server) ws(w http.ResponseWriter, r *http.Request) {
	// The default same-origin check applies: nginx forwards Host with the port ($http_host), so
	// it matches the browser's Origin, and a page on another site cannot read this stream.
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := c.CloseRead(r.Context()) // we never read data; this notices the client leaving
	ch, cancel := s.Hub.Subscribe()
	defer cancel()

	send := func(v any) bool {
		wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
		defer wcancel()
		b, _ := json.Marshal(v)
		return c.Write(wctx, websocket.MessageText, b) == nil
	}
	sendState := func() bool { return send(map[string]any{"type": "state", "state": s.Svc.State()}) }
	if !sendState() {
		return
	}
	var flush <-chan time.Time // set while a state frame is pending: at most one per 100 ms
	for {
		select {
		case <-ctx.Done():
			return
		case <-flush:
			flush = nil
			if !sendState() {
				return
			}
		case m, ok := <-ch:
			if !ok {
				return
			}
			switch m.Type {
			case "state":
				if flush == nil {
					flush = time.After(100 * time.Millisecond)
				}
			case "log":
				if !send(map[string]any{"type": "log", "entry": m.Entry}) {
					return
				}
			case "stage":
				if !send(map[string]any{"type": "stage", "stage": m.Stage, "message": m.Message, "level": m.Level}) {
					return
				}
			}
		}
	}
}
