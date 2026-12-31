package deploy

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"bluegreenlab/internal/release"
)

// Test 13.
func TestStartup(t *testing.T) {
	e := newEnv(t, 0)
	st := e.c.State()
	if st.ActiveInstanceID == nil || *st.ActiveInstanceID != "inst-blue-001" || len(st.Instances) != 1 {
		t.Fatalf("%+v", st)
	}
	in := st.Instances[0]
	if in.Phase != "active" || !in.Traffic || in.Health != "healthy" || in.Environment != "blue" || in.Version != "1.0" {
		t.Fatalf("%+v", in)
	}
	if got := e.sw.list(); !reflect.DeepEqual(got, []string{"bg-inst-blue-001"}) {
		t.Fatalf("switch %v", got)
	}
	if e.rt.removeAll != 1 || !e.hasLog("Initial Blue is live") || st.LastStatus.Message != "Initial Blue is live" || st.LastStatus.Level != "success" {
		t.Fatalf("removeAll %d logs:\n%s", e.rt.removeAll, e.logs())
	}
	spec, _ := e.rt.spec("bg-inst-blue-001")
	if spec.Environment != "blue" || spec.LogToken != "tok" || spec.Network != "bg-net" || spec.ControllerURL != "http://controller:8080" {
		t.Fatalf("%+v", spec)
	}
}

// Test 14.
func TestDeploySuccess(t *testing.T) {
	e := newEnv(t, 0)
	e.stages()
	id, err := e.c.Deploy(rel(func(r *release.Release) { r.Version, r.Message = "2.0", "Hello from version 2" }))
	if err != nil || id != "inst-green-002" {
		t.Fatalf("%q %v", id, err)
	}
	e.c.Wait()
	names, msgs := e.stages()
	if want := []string{"validating", "creating", "health", "switching", "monitoring", "completed"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("stages %v", names)
	}
	if msgs[5] != "Deployment completed: inst-green-002 is live" {
		t.Fatalf("%q", msgs[5])
	}
	g, _ := e.inst("inst-green-002")
	b, _ := e.inst("inst-blue-001")
	if g.Phase != "active" || !g.Traffic || g.Health != "healthy" || g.Version != "2.0" || b.Phase != "standby" || b.Traffic {
		t.Fatalf("green %+v blue %+v", g, b)
	}
	st := e.c.State()
	if *st.ActiveInstanceID != "inst-green-002" || *st.StandbyInstanceID != "inst-blue-001" || st.LiveRelease.Version != "2.0" || st.Busy != "" || st.DeployBusy {
		t.Fatalf("%+v", st)
	}
	if got := e.sw.list(); !reflect.DeepEqual(got, []string{"bg-inst-blue-001", "bg-inst-green-002"}) {
		t.Fatalf("switch %v", got)
	}
	if !st.RollbackAvailable {
		t.Fatal("rollback should be available")
	}
}

// Test 15.
func TestHealthFailure(t *testing.T) {
	e := newEnv(t, 0)
	e.stages()
	id, err := e.c.Deploy(rel(func(r *release.Release) { r.HealthStatus = 500 }))
	if err != nil {
		t.Fatal(err)
	}
	e.c.Wait()
	if n := e.pr.count("bg-" + id); n != 3 {
		t.Fatalf("probes %d", n)
	}
	want := []time.Duration{3 * time.Second, 3 * time.Second}
	if got := e.clk.slept(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sleeps %v", got)
	}
	names, msgs := e.stages()
	if names[len(names)-1] != "failed" || msgs[len(msgs)-1] != "Deployment failed: health checks did not pass" {
		t.Fatalf("%v %v", names, msgs)
	}
	if e.rt.has("bg-"+id) || len(e.sw.list()) != 1 {
		t.Fatalf("candidate kept or switch called: %v", e.sw.list())
	}
	if _, ok := e.inst(id); ok {
		t.Fatal("record not removed")
	}
	st := e.c.State()
	if *st.ActiveInstanceID != "inst-blue-001" || !e.hasLog("Health check 3/3 for inst-green-002: 500") {
		t.Fatalf("%+v\n%s", st, e.logs())
	}
	if st.LastStatus.Level != "error" || st.RollbackAvailable {
		t.Fatalf("%+v", st.LastStatus)
	}
}

// Test 16.
func TestNumbersDoNotSkip(t *testing.T) {
	e := newEnv(t, 0)
	if id := e.deploy(t, nil); id != "inst-green-002" {
		t.Fatal(id)
	}
	// Active is green now, so the next colour is blue.
	if id := e.deploy(t, func(r *release.Release) { r.HealthStatus = 500 }); id != "inst-blue-003" {
		t.Fatal(id)
	}
	if e.rt.has("bg-inst-blue-003") {
		t.Fatal("failed candidate not removed")
	}
	if id := e.deploy(t, nil); id != "inst-blue-003" {
		t.Fatalf("number skipped: %s", id)
	}
	if e.c.State().Instances[len(e.c.State().Instances)-1].InstanceID != "inst-blue-003" {
		t.Fatal("order")
	}
}

// Test 17.
func TestSecondDeployWhileBusyIsRefused(t *testing.T) {
	e := newEnv(t, 0)
	e.clk.gate = make(chan struct{})
	if _, err := e.c.Deploy(rel(func(r *release.Release) { r.HealthStatus = 500 })); err != nil {
		t.Fatal(err)
	}
	e.clk.waitSleeping(t) // the first deploy is parked between health attempts
	_, err := e.c.Deploy(rel(nil))
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.Msg != "Deployment already in progress" {
		t.Fatalf("%v", err)
	}
	if st := e.c.State(); st.Busy != "deploy" || !st.DeployBusy {
		t.Fatalf("%+v", st)
	}
	close(e.clk.gate)
	e.c.Wait()
	if st := e.c.State(); st.Busy != "" {
		t.Fatalf("lock not released: %+v", st)
	}
}

func TestInvalidReleaseChangesNothing(t *testing.T) {
	e := newEnv(t, 0)
	e.stages()
	_, err := e.c.Deploy([]byte(`{"version":""}`))
	var fe *release.FieldError
	if !errors.As(err, &fe) || fe.Field != "version" {
		t.Fatalf("%v", err)
	}
	names, _ := e.stages()
	if !reflect.DeepEqual(names, []string{"validating", "failed"}) || len(e.rt.calls) != 2 { // removeall + create blue
		t.Fatalf("%v %v", names, e.rt.calls)
	}
	if e.c.State().Busy != "" {
		t.Fatal("lock held after invalid release")
	}
}

// Test 18.
func TestSwitchError(t *testing.T) {
	e := newEnv(t, 0)
	e.stages()
	e.sw.err = errors.New("nginx -t: boom")
	id, _ := e.c.Deploy(rel(nil))
	e.c.Wait()
	names, msgs := e.stages()
	if names[len(names)-1] != "failed" || msgs[len(msgs)-1] != "Deployment failed: traffic switch failed: nginx -t: boom" {
		t.Fatalf("%v %v", names, msgs)
	}
	if e.rt.has("bg-"+id) || *e.c.State().ActiveInstanceID != "inst-blue-001" {
		t.Fatal("candidate kept or active moved")
	}
	if b, _ := e.inst("inst-blue-001"); b.Phase != "active" || !b.Traffic {
		t.Fatalf("%+v", b)
	}
	e.sw.err = nil
	if id2 := e.deploy(t, nil); id2 != id { // seq unchanged: same number again
		t.Fatalf("%s vs %s", id2, id)
	}
}

func TestCreateErrorFailsDeploy(t *testing.T) {
	e := newEnv(t, 0)
	e.rt.createErr["inst-green-002"] = errors.New("no space")
	if _, err := e.c.Deploy(rel(nil)); err == nil || !strings.Contains(err.Error(), "no space") {
		t.Fatalf("%v", err)
	}
	if e.c.State().Busy != "" || !e.hasLog("Deployment failed") {
		t.Fatal("lock held or no log")
	}
}

func TestRequestLogCountsAndDockerStatus(t *testing.T) {
	e := newEnv(t, 0)
	e.c.RequestLog("inst-blue-001", "GET", "/api/data", 200, 12)
	e.c.RequestLog("nope", "GET", "/api/data", 200, 12)
	if b, _ := e.inst("inst-blue-001"); b.RequestCount != 1 {
		t.Fatalf("%+v", b)
	}
	if !e.hasLog("inst GET /api/data - 200 (12ms)") {
		t.Fatal(e.logs())
	}
	delete(e.rt.running, "bg-inst-blue-001")
	e.c.RefreshDockerStatus()
	if b, _ := e.inst("inst-blue-001"); b.DockerStatus != "missing" {
		t.Fatalf("%+v", b)
	}
}
