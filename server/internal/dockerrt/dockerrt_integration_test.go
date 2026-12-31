//go:build integration

package dockerrt

import (
	"context"
	"slices"
	"testing"

	"github.com/docker/docker/api/types/network"

	"bluegreenlab/internal/deploy"
)

// Test 34: needs Docker and bg-app:latest (make test-int builds it). It never calls RemoveAll,
// so it cannot touch another stack's containers.
func TestCreateAndRemoveOnRealDocker(t *testing.T) {
	rt, err := New("bg-app:latest")
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if !rt.HasImage() {
		t.Skip("bg-app:latest missing: run make test-int")
	}
	ctx := context.Background()
	netName := "bg-inttest-net"
	if _, err := rt.cli.NetworkCreate(ctx, netName, network.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	defer rt.cli.NetworkRemove(ctx, netName)

	const relJSON = `{"version":"1.0","message":"int","health_status":200,"startup_delay_ms":0,"latency_ms":0,"error_rate":0}`
	name, err := rt.Create(deploy.Spec{InstanceID: "inst-inttest-001", Environment: "blue", ReleaseJSON: relJSON,
		LogToken: "tok", ControllerURL: "http://127.0.0.1:1", Network: netName})
	if err != nil {
		t.Fatal(err)
	}
	removed := false
	defer func() {
		if !removed {
			_ = rt.Remove(name)
		}
	}()

	if name != "bg-inst-inttest-001" {
		t.Fatalf("name %q", name)
	}
	info, err := rt.cli.ContainerInspect(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if !info.State.Running || rt.Status(name) != "running" {
		t.Fatalf("state %+v", info.State)
	}
	if info.Config.Labels["bg.role"] != "application" || info.Config.Labels["bg.instance"] != "inst-inttest-001" || info.Config.Labels["bg.environment"] != "blue" {
		t.Fatalf("labels %v", info.Config.Labels)
	}
	if info.HostConfig.Memory != 128<<20 || info.HostConfig.NanoCPUs != 5e8 {
		t.Fatalf("limits mem %d cpu %d", info.HostConfig.Memory, info.HostConfig.NanoCPUs)
	}
	if !slices.Contains(info.HostConfig.SecurityOpt, "no-new-privileges") {
		t.Fatalf("security %v", info.HostConfig.SecurityOpt)
	}
	if !slices.Contains(info.Config.Env, "RELEASE_JSON="+relJSON) {
		t.Fatalf("env %v", info.Config.Env)
	}

	if err := rt.Remove(name); err != nil {
		t.Fatal(err)
	}
	removed = true
	if got := rt.Status(name); got != "missing" {
		t.Fatalf("after Remove: %q", got)
	}
	if err := rt.Remove(name); err != nil { // removing twice is fine
		t.Fatal(err)
	}
}
