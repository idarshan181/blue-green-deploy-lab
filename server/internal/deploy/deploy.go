// Package deploy is the controller's state machine. It knows nothing about Docker, HTTP or the
// real clock: everything outside goes through Runtime, Switch, Prober and Clock.
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"bluegreenlab/internal/events"
	"bluegreenlab/internal/release"
)

// Spec is what Runtime.Create needs to start one instance.
type Spec struct {
	InstanceID, Environment, ReleaseJSON, LogToken, ControllerURL, Network string
}

// Runtime is the container engine: Docker in production, a map in the tests.
type Runtime interface {
	Create(Spec) (containerName string, err error)
	Remove(containerName string) error
	RemoveAll() error                   // every container labelled bg.role=application
	Status(containerName string) string // Docker state: running, exited, missing
}

// Switch points nginx's app traffic at one container; an error means traffic did not move.
type Switch interface {
	Point(containerName string) error
}

// Prober asks a container's /health-check; err means it could not be reached at all.
type Prober interface {
	Health(containerName string) (status int, err error)
}

// Clock is time as the controller sees it, so tests can step it by hand.
type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error // returns ctx.Err() if cancelled first
}

// Config holds the controller's settings.
type Config struct {
	HealthInterval time.Duration // wait between health checks of a candidate
	MaxAttempts    int           // health checks tried before the candidate is abandoned
	MonitorSeconds int           // how long the old instance stays standby while the new one is watched; 0 = no monitor
	// Passed to every instance: where it logs to, with which token, on which Docker network.
	LogToken, ControllerURL, Network string
}

// ConflictError is an operation refused (HTTP 409); Msg is the text for the user.
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// Instance is one record, in the JSON shape of the API.
type Instance struct {
	InstanceID   string          `json:"instance_id"`
	Environment  string          `json:"environment"`
	Version      string          `json:"version"`
	Release      release.Release `json:"release"`
	Phase        string          `json:"phase"`
	Health       string          `json:"health"`
	Traffic      bool            `json:"traffic"`
	RequestCount int             `json:"request_count"`
	DockerStatus string          `json:"docker_status"`
	CreatedAt    time.Time       `json:"created_at"`
}

type Status struct {
	Message string `json:"message"`
	Level   string `json:"level"`
}

// State is the body of GET /api/state.
type State struct {
	Instances         []Instance       `json:"instances"`
	ActiveInstanceID  *string          `json:"active_instance_id"`
	StandbyInstanceID *string          `json:"standby_instance_id"`
	Busy              string           `json:"busy"`
	DeployBusy        bool             `json:"deploy_busy"`
	RollbackBusy      bool             `json:"rollback_busy"`
	RollbackAvailable bool             `json:"rollback_available"`
	MonitorRemaining  int              `json:"monitor_remaining"`
	LiveRelease       *release.Release `json:"live_release"`
	LastStatus        Status           `json:"last_status"`
	Logs              []events.Entry   `json:"logs"`
}

// record is an Instance plus what only the controller needs.
type record struct {
	Instance
	name string // container name
	num  int    // deployment number, committed to seq once the switch succeeds
}

type Controller struct {
	cfg  Config
	rt   Runtime
	sw   Switch
	pr   Prober
	clk  Clock
	hub  *events.Hub
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup // background deploys and monitors; Wait() joins them

	// sem is the operation lock: a buffered channel so it can be tried (deploy) or waited on
	// with a context (monitor). mu guards the fields below and is never held across a seam call.
	sem chan struct{}

	mu        sync.Mutex
	recs      []*record
	activeID  string
	standbyID string
	seq       int
	busy      string
	remaining int
	status    Status
	monCancel context.CancelFunc
}

func New(cfg Config, rt Runtime, sw Switch, pr Prober, clk Clock, hub *events.Hub) *Controller {
	ctx, stop := context.WithCancel(context.Background())
	return &Controller{cfg: cfg, rt: rt, sw: sw, pr: pr, clk: clk, hub: hub, ctx: ctx, stop: stop, sem: make(chan struct{}, 1)}
}

// Close cancels every background loop. Wait() afterwards joins them.
func (c *Controller) Close() { c.stop() }

// Wait blocks until all background deploys and monitors have ended (tests, shutdown).
func (c *Controller) Wait() { c.wg.Wait() }

// --- operation lock ---

// acquire takes the operation lock for kind or refuses with the 409 text for the running one.
// sem and busy change together under mu, so the refusal text always matches the real holder.
func (c *Controller) acquire(kind string) error {
	c.mu.Lock()
	select {
	case c.sem <- struct{}{}:
		c.busy = kind
		c.mu.Unlock()
		c.hub.State()
		return nil
	default: // a non-blocking try, so it is safe under mu
		defer c.mu.Unlock()
		if c.busy == "deploy" {
			return &ConflictError{"Deployment already in progress"}
		}
		return &ConflictError{"Another operation is in progress"}
	}
}

// acquireWait is acquire for the monitor, which waits its turn instead of failing.
func (c *Controller) acquireWait(ctx context.Context, kind string) bool {
	select {
	case c.sem <- struct{}{}:
		c.mu.Lock()
		c.busy = kind
		c.mu.Unlock()
		c.hub.State()
		return true
	case <-ctx.Done():
		return false
	}
}

// release frees the semaphore and clears busy in one critical section: a client that sees
// deploy_busy=false can start an operation at once without a spurious 409.
func (c *Controller) release() {
	c.mu.Lock()
	c.busy = ""
	<-c.sem
	c.mu.Unlock()
	c.hub.State()
}

// --- logging helpers ---

func (c *Controller) log(level, id, format string, a ...any) {
	c.hub.Log(events.Entry{Timestamp: c.clk.Now(), Level: level, Message: fmt.Sprintf(format, a...), InstanceID: id})
}

// say logs and also sets the status line the page shows.
func (c *Controller) say(level, id, format string, a ...any) {
	c.log(level, id, format, a...)
	c.mu.Lock()
	c.status = Status{fmt.Sprintf(format, a...), level}
	c.mu.Unlock()
	c.hub.State()
}

// stage publishes a progress step (one stage message) and says it too.
func (c *Controller) stage(stage, id, level, format string, a ...any) {
	c.hub.Stage(stage, fmt.Sprintf(format, a...), level)
	c.say(level, id, format, a...)
}

// --- state ---

func (c *Controller) byID(id string) *record {
	for _, r := range c.recs {
		if r.InstanceID == id {
			return r
		}
	}
	return nil
}

// drop removes r from recs, keeping the order the page shows. Callers hold mu.
func (c *Controller) drop(r *record) {
	for i, x := range c.recs {
		if x == r {
			c.recs = append(c.recs[:i], c.recs[i+1:]...)
			return
		}
	}
}

func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := State{
		Instances: []Instance{}, Busy: c.busy, DeployBusy: c.busy == "deploy", RollbackBusy: c.busy == "rollback",
		RollbackAvailable: c.standbyID != "", MonitorRemaining: c.remaining, LastStatus: c.status,
		Logs: c.hub.Entries(),
	}
	for _, r := range c.recs {
		s.Instances = append(s.Instances, r.Instance)
	}
	if a := c.byID(c.activeID); a != nil {
		s.ActiveInstanceID, s.LiveRelease = &a.InstanceID, &a.Release
	}
	if b := c.byID(c.standbyID); b != nil {
		s.StandbyInstanceID = &b.InstanceID
	}
	return s
}

// RequestLog records one request an instance served (from /internal/log).
func (c *Controller) RequestLog(id, method, path string, status, ms int) {
	c.mu.Lock()
	r := c.byID(id)
	if r != nil {
		r.RequestCount++
	}
	c.mu.Unlock()
	if r == nil {
		return // a straggler from an instance already removed
	}
	level := "info"
	if status >= 500 {
		level = "error"
	}
	c.log(level, id, "inst %s %s - %d (%dms)", method, path, status, ms)
	c.hub.State()
}

// RefreshDockerStatus re-reads every record's Docker state (the wiring calls it every 2 s).
func (c *Controller) RefreshDockerStatus() {
	c.mu.Lock()
	names := map[string]string{}
	for _, r := range c.recs {
		names[r.InstanceID] = r.name
	}
	c.mu.Unlock()
	got := map[string]string{}
	for id, n := range names {
		got[id] = c.rt.Status(n) // outside mu: this may call Docker
	}
	c.mu.Lock()
	for id, s := range got {
		if r := c.byID(id); r != nil {
			r.DockerStatus = s
		}
	}
	c.mu.Unlock()
	c.hub.State()
}

// --- building blocks ---

// spawn creates the container and adds a provisioning record.
func (c *Controller) spawn(env string, num int, rel release.Release) (*record, error) {
	id := fmt.Sprintf("inst-%s-%03d", env, num)
	raw, _ := json.Marshal(rel) // cannot fail: Release holds only strings and numbers
	name, err := c.rt.Create(Spec{InstanceID: id, Environment: env, ReleaseJSON: string(raw),
		LogToken: c.cfg.LogToken, ControllerURL: c.cfg.ControllerURL, Network: c.cfg.Network})
	if err != nil {
		return nil, err
	}
	r := &record{name: name, num: num, Instance: Instance{
		InstanceID: id, Environment: env, Version: rel.Version, Release: rel, Phase: "provisioning",
		Health: "unknown", DockerStatus: c.rt.Status(name), CreatedAt: c.clk.Now(),
	}}
	c.mu.Lock()
	c.recs = append(c.recs, r)
	c.mu.Unlock()
	c.hub.State()
	return r, nil
}

// healthy probes up to MaxAttempts times, HealthInterval apart (no sleep after the last).
// Only status 200 passes.
func (c *Controller) healthy(r *record) bool {
	max := c.cfg.MaxAttempts
	for n := 1; n <= max; n++ {
		status, err := c.pr.Health(r.name)
		if err == nil && status == 200 {
			c.log("info", r.InstanceID, "Health check %d/%d for %s: 200", n, max, r.InstanceID)
			return true
		}
		detail := strconv.Itoa(status)
		if err != nil {
			detail = err.Error()
		}
		c.log("warn", r.InstanceID, "Health check %d/%d for %s: %s", n, max, r.InstanceID, detail)
		if n < max && c.clk.Sleep(c.ctx, c.cfg.HealthInterval) != nil {
			return false
		}
	}
	return false
}

// remove takes a record out of service: phase, Docker removal, then it leaves the list and
// any pointer to it is cleared.
func (c *Controller) remove(r *record, phase string) {
	c.mu.Lock()
	r.Phase, r.Traffic = phase, false
	c.mu.Unlock()
	c.hub.State()
	if err := c.rt.Remove(r.name); err != nil {
		c.log("warn", r.InstanceID, "Removing %s: %v", r.name, err)
	}
	c.mu.Lock()
	c.drop(r)
	if c.standbyID == r.InstanceID {
		c.standbyID = ""
	}
	if c.activeID == r.InstanceID {
		c.activeID = ""
	}
	c.mu.Unlock()
	c.hub.State()
}

// nextColour is the opposite of the active record's colour (blue when nothing is active).
func (c *Controller) nextColour() (string, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	env := "blue"
	if a := c.byID(c.activeID); a != nil && a.Environment == "blue" {
		env = "green"
	}
	return env, c.seq + 1
}

// --- startup ---

// Startup starts inst-blue-001 with the default manifest and points traffic at it.
func (c *Controller) Startup() error {
	if err := c.acquire("restart"); err != nil {
		return err
	}
	defer c.release()
	return c.boot()
}

// boot is Startup without the lock: Restart reuses it.
func (c *Controller) boot() error {
	if err := c.rt.RemoveAll(); err != nil {
		return fmt.Errorf("remove old instances: %w", err)
	}
	r, err := c.spawn("blue", 1, release.Default())
	if err != nil {
		return fmt.Errorf("start inst-blue-001: %w", err)
	}
	if !c.healthy(r) {
		c.remove(r, "unhealthy")
		return fmt.Errorf("inst-blue-001 did not pass its health checks")
	}
	if err := c.sw.Point(r.name); err != nil {
		c.remove(r, "terminating")
		return fmt.Errorf("point traffic at inst-blue-001: %w", err)
	}
	c.mu.Lock()
	r.Phase, r.Health, r.Traffic = "active", "healthy", true
	c.activeID, c.seq = r.InstanceID, 1
	c.mu.Unlock()
	c.say("success", r.InstanceID, "Initial Blue is live")
	return nil
}

// --- deploy ---

// Deploy validates the manifest, starts the candidate and returns its id. The health checks,
// the switch and the monitor run in the background with the operation lock held.
func (c *Controller) Deploy(raw []byte) (string, error) {
	if err := c.acquire("deploy"); err != nil {
		return "", err
	}
	c.stage("validating", "", "info", "Validating release")
	rel, err := release.Parse(raw)
	if err != nil {
		c.stage("failed", "", "error", "Deployment failed: invalid release: %v", err)
		c.release()
		return "", err
	}
	env, num := c.nextColour()
	id := fmt.Sprintf("inst-%s-%03d", env, num)
	c.stage("creating", id, "info", "Creating %s", id)
	r, err := c.spawn(env, num, rel)
	if err != nil {
		c.stage("failed", id, "error", "Deployment failed: could not start %s: %v", id, err)
		c.release()
		return "", err
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		defer c.release()
		c.finishDeploy(r)
	}()
	return id, nil
}

func (c *Controller) finishDeploy(r *record) {
	id := r.InstanceID
	c.stage("health", id, "info", "Checking health of %s", id)
	if !c.healthy(r) {
		c.stage("failed", id, "error", "Deployment failed: health checks did not pass")
		c.remove(r, "unhealthy")
		return
	}
	c.stage("switching", id, "info", "Switching traffic to %s", id)
	if err := c.sw.Point(r.name); err != nil {
		c.stage("failed", id, "error", "Deployment failed: traffic switch failed: %v", err)
		c.remove(r, "terminating")
		return
	}
	c.commit(r)
	c.cancelMonitor() // a monitor from an earlier deploy must not watch the new active instance
	c.startMonitor()
	c.stage("monitoring", id, "info", "Monitoring %s", id)
	c.stage("completed", id, "success", "Deployment completed: %s is live", id)
}

// commit makes r the active record after a successful switch. The old active becomes the
// standby; a standby that already existed is replaced (one standby at most).
func (c *Controller) commit(r *record) {
	c.mu.Lock()
	old := c.byID(c.standbyID)
	c.mu.Unlock()
	if old != nil {
		c.log("info", old.InstanceID, "Replacing standby %s", old.InstanceID)
		c.remove(old, "terminating")
	}
	c.mu.Lock()
	if a := c.byID(c.activeID); a != nil {
		a.Phase, a.Traffic = "standby", false
		c.standbyID = a.InstanceID
	}
	r.Phase, r.Health, r.Traffic = "active", "healthy", true
	c.activeID, c.seq = r.InstanceID, r.num // the number is committed only now, so failures never skip one
	c.mu.Unlock()
	c.hub.State()
}
