package deploy

import (
	"errors"
	"reflect"
	"runtime"
	"testing"
	"time"

	"bluegreenlab/internal/release"
)

// waitIdle waits until the operation lock is free (the deploy goroutine has finished).
// Monitor tests cannot use Wait(): the monitor is parked on the gated clock and Wait joins it.
func (e *env) waitIdle(t *testing.T) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if e.c.State().Busy == "" {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("controller stayed busy")
}

func conflict(t *testing.T, err error, msg string) {
	t.Helper()
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.Msg != msg {
		t.Fatalf("want conflict %q, got %v", msg, err)
	}
}

// Test 19.
func TestRollback(t *testing.T) {
	e := newEnv(t, 0)
	e.deploy(t, nil) // green-002 live, blue-001 standby
	id, err := e.c.Rollback()
	if err != nil || id != "inst-blue-001" {
		t.Fatalf("%q %v", id, err)
	}
	st := e.c.State()
	if *st.ActiveInstanceID != "inst-blue-001" || st.StandbyInstanceID != nil || st.RollbackAvailable || len(st.Instances) != 1 {
		t.Fatalf("%+v", st)
	}
	if b, _ := e.inst("inst-blue-001"); b.Phase != "active" || !b.Traffic {
		t.Fatalf("%+v", b)
	}
	if e.rt.has("bg-inst-green-002") {
		t.Fatal("newer instance not removed")
	}
	if want := []string{"bg-inst-blue-001", "bg-inst-green-002", "bg-inst-blue-001"}; !reflect.DeepEqual(e.sw.list(), want) {
		t.Fatalf("switch %v", e.sw.list())
	}
	if !e.hasLog("Rollback started") || !e.hasLog("Rollback completed") || st.LastStatus.Message != "Rollback completed" {
		t.Fatal(e.logs())
	}
	// The number of the removed instance is not reused: the next deploy is 003.
	if id := e.deploy(t, nil); id != "inst-green-003" {
		t.Fatal(id)
	}
}

// Test 20.
func TestRollbackRefusals(t *testing.T) {
	e := newEnv(t, 0)
	_, err := e.c.Rollback()
	conflict(t, err, "No standby to roll back to")

	e.deploy(t, nil)
	e.pr.script["bg-inst-blue-001"] = []int{503}
	_, err = e.c.Rollback()
	conflict(t, err, "Standby inst-blue-001 is not healthy")
	if *e.c.State().ActiveInstanceID != "inst-green-002" || len(e.sw.list()) != 2 {
		t.Fatal("rollback changed something despite the refusal")
	}
}

// Test 21.
func TestTerminateRefusals(t *testing.T) {
	e := newEnv(t, 0)
	_, err := e.c.Terminate("inst-blue-001")
	conflict(t, err, "Cannot terminate the only healthy production instance")
	if !e.rt.has("bg-inst-blue-001") {
		t.Fatal("removed despite refusal")
	}
	if _, err := e.c.Terminate("inst-nope-009"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("%v", err)
	}
}

// Test 22.
func TestTerminateStandbyStopsMonitor(t *testing.T) {
	e := newEnv(t, 30)
	e.clk.gate = make(chan struct{})
	e.c.Deploy(rel(nil))
	e.waitIdle(t)
	e.clk.waitSleeping(t)
	if e.c.State().MonitorRemaining != 30 {
		t.Fatalf("%+v", e.c.State())
	}
	if id, err := e.c.Terminate("inst-blue-001"); err != nil || id != "inst-blue-001" {
		t.Fatalf("%q %v", id, err)
	}
	e.c.Wait() // the monitor returns on its own once cancelled
	st := e.c.State()
	if st.StandbyInstanceID != nil || st.RollbackAvailable || st.MonitorRemaining != 0 || len(st.Instances) != 1 || e.rt.has("bg-inst-blue-001") {
		t.Fatalf("%+v", st)
	}
}

// Test 23.
func TestMonitorTerminatesStandbyAtZero(t *testing.T) {
	e := newEnv(t, 3)
	e.clk.gate = make(chan struct{})
	e.c.Deploy(rel(nil))
	e.waitIdle(t)
	e.clk.waitSleeping(t)
	for want := 2; want >= 1; want-- {
		e.clk.tick(t)
		e.clk.waitSleeping(t) // the monitor finished that second and is waiting for the next
		if got := e.c.State().MonitorRemaining; got != want {
			t.Fatalf("remaining %d, want %d", got, want)
		}
	}
	e.clk.tick(t)
	e.c.Wait()
	st := e.c.State()
	if st.StandbyInstanceID != nil || st.MonitorRemaining != 0 || e.rt.has("bg-inst-blue-001") || !e.hasLog("Auto-terminating standby inst-blue-001") {
		t.Fatalf("%+v\n%s", st, e.logs())
	}
	if *st.ActiveInstanceID != "inst-green-002" || e.pr.count("bg-inst-green-002") != 1+3 { // deploy's check + one per second
		t.Fatalf("active %v probes %d", *st.ActiveInstanceID, e.pr.count("bg-inst-green-002"))
	}
}

// Test 24.
func TestMonitorAutoRollback(t *testing.T) {
	e := newEnv(t, 30)
	e.clk.gate = make(chan struct{})
	e.c.Deploy(rel(nil))
	e.waitIdle(t)
	// After the deploy's own healthy check, the first monitor probe passes and the second fails.
	e.pr.script["bg-inst-green-002"] = []int{200, 500}
	e.clk.waitSleeping(t)
	e.clk.tick(t)
	e.clk.waitSleeping(t)
	e.clk.tick(t)
	e.c.Wait()
	st := e.c.State()
	if *st.ActiveInstanceID != "inst-blue-001" || st.MonitorRemaining != 0 || e.rt.has("bg-inst-green-002") {
		t.Fatalf("%+v\n%s", st, e.logs())
	}
	if !e.hasLog("Auto-rollback during monitor") || !e.hasLog("Rollback completed") {
		t.Fatal(e.logs())
	}
}

// Test 25.
func TestSecondDeployDuringMonitorReplacesStandby(t *testing.T) {
	e := newEnv(t, 30)
	e.clk.gate = make(chan struct{})
	e.c.Deploy(rel(nil))
	e.waitIdle(t)
	e.clk.waitSleeping(t)
	id, err := e.c.Deploy(rel(func(r *release.Release) { r.Version = "3.0" }))
	if err != nil || id != "inst-blue-003" {
		t.Fatalf("%q %v", id, err)
	}
	e.waitIdle(t)
	st := e.c.State()
	if *st.ActiveInstanceID != "inst-blue-003" || *st.StandbyInstanceID != "inst-green-002" || len(st.Instances) != 2 {
		t.Fatalf("%+v", st)
	}
	if e.rt.has("bg-inst-blue-001") || !e.hasLog("Replacing standby inst-blue-001") {
		t.Fatal(e.logs())
	}
	if st.MonitorRemaining != 30 {
		t.Fatalf("monitor not restarted: %d", st.MonitorRemaining)
	}
}

// Test 26.
func TestRestart(t *testing.T) {
	e := newEnv(t, 30)
	e.clk.gate = make(chan struct{})
	e.c.Deploy(rel(nil))
	e.waitIdle(t)
	e.clk.waitSleeping(t)
	r, err := e.c.Restart()
	if err != nil || r != release.Default() {
		t.Fatalf("%+v %v", r, err)
	}
	e.c.Wait()
	st := e.c.State()
	if e.rt.removeAll != 2 || len(st.Instances) != 1 || *st.ActiveInstanceID != "inst-blue-001" || st.StandbyInstanceID != nil || st.MonitorRemaining != 0 {
		t.Fatalf("removeAll %d %+v", e.rt.removeAll, st)
	}
	if len(e.rt.running) != 1 || !e.rt.has("bg-inst-blue-001") {
		t.Fatalf("%v", e.rt.running)
	}
	close(e.clk.gate) // numbering restarted: the next deploy is 002 again
	if id := e.deploy(t, nil); id != "inst-green-002" {
		t.Fatal(id)
	}
}

// A refused auto-rollback must still end the monitor: countdown cleared, nothing left running,
// and the refusal shown as an error.
func TestMonitorRefusedAutoRollbackCleansUp(t *testing.T) {
	e := newEnv(t, 30)
	e.clk.gate = make(chan struct{})
	e.c.Deploy(rel(nil))
	e.waitIdle(t)
	e.pr.script["bg-inst-green-002"] = []int{500} // the active fails its first monitor probe
	e.pr.script["bg-inst-blue-001"] = []int{503}  // and the standby is no better
	e.clk.waitSleeping(t)
	e.clk.tick(t)
	e.c.Wait() // returns only because the monitor exited
	st := e.c.State()
	e.c.mu.Lock()
	running := e.c.monCancel != nil
	e.c.mu.Unlock()
	if st.MonitorRemaining != 0 || running || st.LastStatus.Level != "error" || *st.ActiveInstanceID != "inst-green-002" {
		t.Fatalf("%+v running=%v\n%s", st, running, e.logs())
	}
}

// A refused rollback reports the refusal and does not leave "Rollback started" as the status.
func TestRefusedRollbackStatus(t *testing.T) {
	e := newEnv(t, 0)
	e.deploy(t, nil)
	before := e.c.State().LastStatus
	e.pr.script["bg-inst-blue-001"] = []int{503}
	e.c.Rollback()
	got := e.c.State().LastStatus
	if got.Level != "error" || got == before || got.Message == "Rollback started" {
		t.Fatalf("%+v", got)
	}
}

// busy=false in State means the lock is free: the next operation must never see a 409.
func TestBusyClearedMeansLockFree(t *testing.T) {
	e := newEnv(t, 0)
	for i := 0; i < 30; i++ {
		if _, err := e.c.Deploy(rel(nil)); err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		for e.c.State().Busy != "" {
			runtime.Gosched()
		}
	}
	e.c.Wait()
}
