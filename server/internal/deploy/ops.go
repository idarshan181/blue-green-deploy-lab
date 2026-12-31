package deploy

import (
	"context"
	"errors"
	"time"

	"bluegreenlab/internal/release"
)

// ErrNotFound is returned for an instance id with no record (HTTP 404).
var ErrNotFound = errors.New("unknown instance")

// --- rollback ---

// Rollback moves traffic back to the standby and removes the active instance.
func (c *Controller) Rollback() (string, error) {
	if err := c.acquire("rollback"); err != nil {
		return "", err
	}
	defer c.release()
	return c.rollback()
}

// rollback runs with the lock held (by Rollback or by the monitor).
func (c *Controller) rollback() (string, error) {
	c.mu.Lock()
	sb, old := c.byID(c.standbyID), c.byID(c.activeID)
	c.mu.Unlock()
	if sb == nil {
		c.say("error", "", "Rollback refused: no standby to roll back to")
		return "", &ConflictError{"No standby to roll back to"}
	}
	// Plain log, not say(): until the switch succeeds a refused rollback must leave last_status
	// as it was (PLAN: "nothing changes"), apart from reporting the refusal itself.
	c.log("info", sb.InstanceID, "Rollback started")
	// One probe: never hand traffic to a standby that has died since the deploy.
	if status, err := c.pr.Health(sb.name); err != nil || status != 200 {
		c.say("error", sb.InstanceID, "Rollback refused: standby %s failed its health check", sb.InstanceID)
		return "", &ConflictError{"Standby " + sb.InstanceID + " is not healthy"}
	}
	if err := c.sw.Point(sb.name); err != nil {
		c.say("error", sb.InstanceID, "Rollback failed: traffic switch failed: %v", err)
		return "", &ConflictError{"Rollback failed: traffic switch failed: " + err.Error()}
	}
	c.mu.Lock()
	sb.Phase, sb.Health, sb.Traffic = "active", "healthy", true
	c.activeID, c.standbyID = sb.InstanceID, ""
	if old != nil {
		// Same critical section as the promotion: cancelMonitor pushes a state frame next, and
		// two records must never carry traffic in one frame.
		old.Phase, old.Traffic = "terminating", false
	}
	c.mu.Unlock()
	// Before remove(old): the monitor watches the active instance, which is about to be removed.
	c.cancelMonitor()
	if old != nil {
		c.remove(old, "terminating")
	}
	c.say("success", sb.InstanceID, "Rollback completed")
	return sb.InstanceID, nil
}

// --- terminate ---

// Terminate removes one instance. The only instance that is refused is the active healthy one:
// it is the only one serving traffic (an unhealthy active or any standby may go).
func (c *Controller) Terminate(id string) (string, error) {
	c.mu.Lock()
	known := c.byID(id) != nil
	c.mu.Unlock()
	if !known {
		return "", ErrNotFound
	}
	if err := c.acquire("terminate"); err != nil {
		return "", err
	}
	defer c.release()
	c.mu.Lock()
	r := c.byID(id) // it may have gone while we waited for the lock
	wasStandby := c.standbyID == id
	refuse := r != nil && r.Traffic && r.Health == "healthy"
	c.mu.Unlock()
	switch {
	case r == nil:
		return "", ErrNotFound
	case refuse:
		c.log("warn", id, "Refused to terminate %s: it is the only healthy production instance", id)
		return "", &ConflictError{"Cannot terminate the only healthy production instance"}
	}
	c.say("info", id, "Terminating %s", id)
	c.remove(r, "terminating")
	if wasStandby {
		c.cancelMonitor() // nothing left to watch over
	}
	c.say("success", id, "Terminated %s", id)
	return id, nil
}

// --- restart ---

// Restart throws everything away and starts Blue v1 again.
func (c *Controller) Restart() (release.Release, error) {
	if err := c.acquire("restart"); err != nil {
		return release.Release{}, err
	}
	defer c.release()
	c.cancelMonitor()
	c.say("info", "", "Restart started")
	c.mu.Lock()
	c.recs, c.activeID, c.standbyID, c.seq = nil, "", "", 0
	c.mu.Unlock()
	c.hub.State()
	return release.Default(), c.boot() // boot removes every labelled container first
}

// --- monitor ---

// startMonitor watches the new active instance for MonitorSeconds (0 turns it off).
func (c *Controller) startMonitor() {
	if c.cfg.MonitorSeconds <= 0 {
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.mu.Lock()
	c.monCancel, c.remaining = cancel, c.cfg.MonitorSeconds
	c.mu.Unlock()
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.monitor(ctx)
	}()
}

// cancelMonitor stops the running monitor, if any. A cancelled monitor never touches
// state again: it re-checks its context under mu before every write.
func (c *Controller) cancelMonitor() {
	c.mu.Lock()
	if c.monCancel != nil {
		c.monCancel()
		c.monCancel = nil
	}
	c.remaining = 0
	c.mu.Unlock()
	c.hub.State()
}

func (c *Controller) monitor(ctx context.Context) {
	// Every exit not caused by cancellation (a refused auto-rollback, a vanished active
	// instance) must clear the countdown, or the page shows it stuck forever. A cancelled
	// monitor leaves state alone: whoever cancelled it already reset it.
	defer func() {
		c.mu.Lock()
		if ctx.Err() == nil {
			c.remaining, c.monCancel = 0, nil
		}
		c.mu.Unlock()
		c.hub.State()
	}()
	for {
		if c.clk.Sleep(ctx, time.Second) != nil {
			return
		}
		c.mu.Lock()
		if ctx.Err() != nil {
			c.mu.Unlock()
			return
		}
		c.remaining--
		left := c.remaining
		a := c.byID(c.activeID)
		c.mu.Unlock()
		c.hub.State()
		if a == nil {
			return // the active instance was removed: nothing left to watch
		}
		// One failed probe is enough, as the brief words it.
		if status, err := c.pr.Health(a.name); err != nil || status != 200 {
			if ctx.Err() != nil {
				return // cancelled while probing: log nothing
			}
			c.log("warn", a.InstanceID, "Auto-rollback during monitor")
			c.monitorOp(ctx, "rollback", func() { _, _ = c.rollback() })
			return
		}
		if left <= 0 {
			c.monitorOp(ctx, "terminate", c.autoTerminate)
			return
		}
	}
}

// monitorOp waits for the operation lock, then runs fn unless the monitor was cancelled
// meanwhile (a user rollback, a new deploy... got there first).
func (c *Controller) monitorOp(ctx context.Context, kind string, fn func()) {
	if !c.acquireWait(ctx, kind) {
		return
	}
	defer c.release()
	if ctx.Err() == nil {
		fn()
	}
}

func (c *Controller) autoTerminate() {
	c.mu.Lock()
	sb := c.byID(c.standbyID)
	c.mu.Unlock()
	if sb != nil {
		c.say("info", sb.InstanceID, "Auto-terminating standby %s", sb.InstanceID)
		c.remove(sb, "terminating")
	}
	c.cancelMonitor()
}
