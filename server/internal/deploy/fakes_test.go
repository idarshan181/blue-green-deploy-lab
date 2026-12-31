package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"bluegreenlab/internal/events"
	"bluegreenlab/internal/release"
)

// fakeRuntime is an in-memory Docker: a map of running containers plus a call log.
type fakeRuntime struct {
	mu        sync.Mutex
	running   map[string]Spec
	calls     []string
	createErr map[string]error // by instance id
	removeAll int
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{running: map[string]Spec{}, createErr: map[string]error{}}
}

func (r *fakeRuntime) Create(s Spec) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, "create "+s.InstanceID)
	if err := r.createErr[s.InstanceID]; err != nil {
		return "", err
	}
	name := "bg-" + s.InstanceID
	r.running[name] = s
	return name, nil
}

func (r *fakeRuntime) Remove(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, "remove "+name)
	delete(r.running, name)
	return nil
}

func (r *fakeRuntime) RemoveAll() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, "removeall")
	r.removeAll++
	r.running = map[string]Spec{}
	return nil
}

func (r *fakeRuntime) Status(name string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.running[name]; ok {
		return "running"
	}
	return "missing"
}

func (r *fakeRuntime) has(name string) bool { return r.Status(name) == "running" }

func (r *fakeRuntime) spec(name string) (Spec, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.running[name]
	return s, ok
}

// fakeSwitch records every target.
type fakeSwitch struct {
	mu      sync.Mutex
	targets []string
	err     error
}

func (s *fakeSwitch) Point(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.targets = append(s.targets, name)
	return s.err
}

func (s *fakeSwitch) list() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.targets...)
}

// fakeProber answers from a per-container script first, then from the manifest the
// container was created with (a missing container is an error), like a real instance would.
type fakeProber struct {
	mu     sync.Mutex
	rt     *fakeRuntime
	script map[string][]int // consumed front to back, then the manifest decides
	probes map[string]int
}

func (p *fakeProber) Health(name string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.probes[name]++
	if q := p.script[name]; len(q) > 0 {
		p.script[name] = q[1:]
		return q[0], nil
	}
	s, ok := p.rt.spec(name)
	if !ok {
		return 0, errors.New("connection refused")
	}
	var r release.Release
	_ = json.Unmarshal([]byte(s.ReleaseJSON), &r)
	return r.HealthStatus, nil
}

func (p *fakeProber) count(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.probes[name]
}

// fakeClock records sleeps and never really waits. With gate set, every Sleep announces itself
// on arrived and then waits for a tick (or for ctx), so a test can step background loops by hand.
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	sleeps  []time.Duration
	gate    chan struct{}
	arrived chan struct{}
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC), arrived: make(chan struct{}, 1000)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.sleeps = append(c.sleeps, d)
	gate := c.gate
	c.mu.Unlock()
	if gate != nil {
		c.arrived <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	return ctx.Err()
}

func (c *fakeClock) slept() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration{}, c.sleeps...)
}

// waitSleeping blocks until some goroutine is parked in a gated Sleep.
func (c *fakeClock) waitSleeping(t *testing.T) {
	t.Helper()
	select {
	case <-c.arrived:
	case <-time.After(2 * time.Second):
		t.Fatal("nobody is sleeping on the clock")
	}
}

// tick releases one gated Sleep.
func (c *fakeClock) tick(t *testing.T) {
	t.Helper()
	select {
	case c.gate <- struct{}{}:
	case <-time.After(2 * time.Second):
		t.Fatal("nobody to tick")
	}
}

// env bundles a controller with all its fakes.
type env struct {
	c   *Controller
	rt  *fakeRuntime
	sw  *fakeSwitch
	pr  *fakeProber
	clk *fakeClock
	hub *events.Hub
	sub <-chan events.Msg
}

// newEnv builds a controller (monitor off unless monitor > 0) and runs Startup.
func newEnv(t *testing.T, monitor int) *env {
	t.Helper()
	e := &env{rt: newFakeRuntime(), sw: &fakeSwitch{}, clk: newFakeClock(), hub: events.New()}
	e.pr = &fakeProber{rt: e.rt, script: map[string][]int{}, probes: map[string]int{}}
	e.c = New(Config{
		HealthInterval: 3 * time.Second, MaxAttempts: 3, MonitorSeconds: monitor,
		LogToken: "tok", ControllerURL: "http://controller:8080", Network: "bg-net",
	}, e.rt, e.sw, e.pr, e.clk, e.hub)
	e.sub, _ = e.hub.Subscribe()
	t.Cleanup(e.c.Close)
	if err := e.c.Startup(); err != nil {
		t.Fatal(err)
	}
	return e
}

func rel(mod func(*release.Release)) []byte {
	r := release.Default()
	if mod != nil {
		mod(&r)
	}
	b, _ := json.Marshal(r)
	return b
}

// deploy runs a deploy to the end and returns the candidate id.
func (e *env) deploy(t *testing.T, mod func(*release.Release)) string {
	t.Helper()
	id, err := e.c.Deploy(rel(mod))
	if err != nil {
		t.Fatal(err)
	}
	e.c.Wait()
	return id
}

// stages drains the subscription and returns the stage names in order.
func (e *env) stages() (names []string, msgs []string) {
	for {
		select {
		case m := <-e.sub:
			if m.Type == "stage" {
				names = append(names, m.Stage)
				msgs = append(msgs, m.Message)
			}
		default:
			return
		}
	}
}

func (e *env) inst(id string) (Instance, bool) {
	for _, in := range e.c.State().Instances {
		if in.InstanceID == id {
			return in, true
		}
	}
	return Instance{}, false
}

func (e *env) hasLog(sub string) bool {
	for _, l := range e.hub.Entries() {
		if strings.Contains(l.Message, sub) {
			return true
		}
	}
	return false
}

func (e *env) logs() string {
	var b strings.Builder
	for _, l := range e.hub.Entries() {
		fmt.Fprintf(&b, "%s|%s\n", l.Level, l.Message)
	}
	return b.String()
}
