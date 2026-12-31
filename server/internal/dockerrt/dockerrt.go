// Package dockerrt holds the real adapters that talk to Docker and to the instances:
// the Runtime (Docker SDK), the nginx exec used by nginxswitch, and the HTTP Prober.
package dockerrt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"

	"bluegreenlab/internal/deploy"
	"bluegreenlab/internal/nginxswitch"
)

const roleLabel = "bg.role=application"

type Runtime struct {
	cli   *client.Client
	image string
}

// New connects with the usual DOCKER_HOST settings and negotiates the API version.
func New(image string) (*Runtime, error) {
	cli, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	if err != nil {
		return nil, err
	}
	return &Runtime{cli: cli, image: image}, nil
}

func (r *Runtime) Close() error { return r.cli.Close() }

func ctx(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

// HasImage reports whether the app image exists locally.
func (r *Runtime) HasImage() bool {
	c, cancel := ctx(10 * time.Second)
	defer cancel()
	_, err := r.cli.ImageInspect(c, r.image)
	return err == nil
}

// Create starts bg-<instance id> on the spec's network, where its name is its DNS name.
func (r *Runtime) Create(s deploy.Spec) (string, error) {
	name := "bg-" + s.InstanceID
	c, cancel := ctx(30 * time.Second)
	defer cancel()
	// Numbers are reused after a restart, and an earlier Remove may have failed: a leftover
	// container with this name would make Create fail with "name in use" for good. Ours alone
	// carry the bg-inst- prefix, so force-remove it first; "not found" is the normal case.
	if err := r.cli.ContainerRemove(c, name, container.RemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
		return "", fmt.Errorf("clear old %s: %w", name, err)
	}
	resp, err := r.cli.ContainerCreate(c,
		&container.Config{
			Image: r.image,
			Env: []string{"RELEASE_JSON=" + s.ReleaseJSON, "INSTANCE_ID=" + s.InstanceID, "ENVIRONMENT=" + s.Environment,
				"CONTROLLER_URL=" + s.ControllerURL, "LOG_TOKEN=" + s.LogToken},
			Labels: map[string]string{"bg.role": "application", "bg.instance": s.InstanceID, "bg.environment": s.Environment},
		},
		&container.HostConfig{
			Resources:   container.Resources{Memory: 128 << 20, NanoCPUs: 5e8 /* 0.5 CPU */},
			SecurityOpt: []string{"no-new-privileges"},
		},
		&network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{s.Network: {}}},
		nil, name)
	if err != nil {
		return "", fmt.Errorf("create %s: %w", name, err)
	}
	if err := r.cli.ContainerStart(c, resp.ID, container.StartOptions{}); err != nil {
		_ = r.cli.ContainerRemove(c, resp.ID, container.RemoveOptions{Force: true})
		return "", fmt.Errorf("start %s: %w", name, err)
	}
	return name, nil
}

// Remove kills and deletes the container; one that is already gone is not an error.
func (r *Runtime) Remove(name string) error {
	c, cancel := ctx(20 * time.Second)
	defer cancel()
	err := r.cli.ContainerRemove(c, name, container.RemoveOptions{Force: true})
	if err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("remove %s: %w", name, err)
	}
	return nil
}

// RemoveAll deletes every container labelled bg.role=application, and only those.
func (r *Runtime) RemoveAll() error {
	c, cancel := ctx(60 * time.Second)
	defer cancel()
	list, err := r.cli.ContainerList(c, container.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("label", roleLabel))})
	if err != nil {
		return fmt.Errorf("list containers: %w", err)
	}
	var errs []error
	for _, ct := range list {
		if err := r.cli.ContainerRemove(c, ct.ID, container.RemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Status is Docker's state for the container (running, exited, ...) or "missing".
func (r *Runtime) Status(name string) string {
	c, cancel := ctx(5 * time.Second)
	defer cancel()
	info, err := r.cli.ContainerInspect(c, name)
	if err != nil {
		if errdefs.IsNotFound(err) {
			return "missing"
		}
		return "unknown"
	}
	return info.State.Status
}

// Exec runs cmd in a container and returns its output. A container that is absent or stopped
// gives nginxswitch.ErrNotRunning; a non-zero exit gives nginxswitch.ErrExit.
func (r *Runtime) Exec(ctr string, cmd ...string) (string, error) {
	c, cancel := ctx(15 * time.Second)
	defer cancel()
	created, err := r.cli.ContainerExecCreate(c, ctr, container.ExecOptions{Cmd: cmd, AttachStdout: true, AttachStderr: true})
	if err != nil {
		if errdefs.IsNotFound(err) || errdefs.IsConflict(err) { // Docker says 409 for a stopped container
			return "", nginxswitch.ErrNotRunning
		}
		return "", fmt.Errorf("exec create in %s: %w", ctr, err)
	}
	att, err := r.cli.ContainerExecAttach(c, created.ID, container.ExecAttachOptions{})
	if err != nil {
		return "", fmt.Errorf("exec attach in %s: %w", ctr, err)
	}
	defer att.Close()
	var out bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &out, att.Reader); err != nil { // returns at EOF, when the command ends
		return out.String(), fmt.Errorf("exec read in %s: %w", ctr, err)
	}
	// After EOF, inspect can still say Running=true with exit code 0: wait until it is false.
	for {
		info, err := r.cli.ContainerExecInspect(c, created.ID)
		if err != nil {
			return out.String(), fmt.Errorf("exec inspect in %s: %w", ctr, err)
		}
		if !info.Running {
			if info.ExitCode != 0 {
				return strings.TrimSpace(out.String()), fmt.Errorf("%w %d", nginxswitch.ErrExit, info.ExitCode)
			}
			return out.String(), nil
		}
		select {
		case <-c.Done():
			return out.String(), fmt.Errorf("exec in %s: %w", ctr, c.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// HTTPProber is the real Prober: GET http://<container>:8000/health-check.
type HTTPProber struct{ client http.Client }

// NewHTTPProber: keep-alives off, so every probe is a fresh connection and a dead instance shows up at once.
func NewHTTPProber(timeout time.Duration) *HTTPProber {
	return &HTTPProber{http.Client{Timeout: timeout, Transport: &http.Transport{DisableKeepAlives: true}}}
}

func (p *HTTPProber) Health(name string) (int, error) {
	resp, err := p.client.Get("http://" + name + ":8000/health-check")
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}
