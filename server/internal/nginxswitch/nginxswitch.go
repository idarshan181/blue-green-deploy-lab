// Package nginxswitch is the real Switch: it rewrites nginx's upstream file and reloads nginx.
package nginxswitch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const file = "active-upstream.conf"

// appPort is the port every app instance listens on inside its container (cmd/app).
const appPort = 8000

var (
	// ErrExit marks a command that ran and exited non-zero: nginx looked at our file and said no.
	ErrExit = errors.New("exit code")
	// ErrNotRunning marks an exec that could not run because the nginx container is not up.
	ErrNotRunning = errors.New("nginx container not running")
)

// Execer runs a command inside a container; implemented by dockerrt over Docker exec.
type Execer interface {
	Exec(container string, cmd ...string) (string, error)
}

// Switch is the real deploy.Switch: it rewrites the upstream file in Dir and reloads nginx.
type Switch struct {
	Dir   string // the directory mounted into nginx (not a single file: a rename would be invisible there)
	Nginx string // nginx container name
	Exec  Execer
}

// Render is the content of the upstream file that sends app traffic to container.
func Render(container string) string {
	return fmt.Sprintf("upstream application { server %s:%d; }\n", container, appPort)
}

// Point makes nginx send /api/data to container.
func (s *Switch) Point(container string) error {
	path := filepath.Join(s.Dir, file)
	old, oldErr := os.ReadFile(path) // read first: if nginx refuses the new file we put this back
	if err := writeAtomic(path, []byte(Render(container))); err != nil {
		return err
	}
	// -t before reload: nginx checks the file without loading it, so a bad file never goes live.
	for _, cmd := range [][]string{{"nginx", "-t"}, {"nginx", "-s", "reload"}} {
		out, err := s.Exec.Exec(s.Nginx, cmd...)
		switch {
		case err == nil:
		case errors.Is(err, ErrNotRunning):
			return nil // first start: nginx reads the file when it starts
		default:
			// Whatever went wrong (rejected file or exec failure) we cannot tell what nginx runs
			// now, so put the previous file back and reload it. A restore failure is reported too.
			return errors.Join(fmt.Errorf("%v: %w: %s", cmd, err, out), s.restore(path, old, oldErr))
		}
	}
	return nil
}

// restore puts the previous file back and reloads it. There is nothing to restore on the
// very first write (oldErr != nil).
func (s *Switch) restore(path string, old []byte, oldErr error) error {
	if oldErr != nil {
		return nil
	}
	if err := writeAtomic(path, old); err != nil {
		return fmt.Errorf("restoring previous upstream file: %w", err)
	}
	if _, err := s.Exec.Exec(s.Nginx, "nginx", "-s", "reload"); err != nil {
		return fmt.Errorf("reloading restored upstream file: %w", err)
	}
	return nil
}

// writeAtomic replaces path via a temp file in the same directory and a rename, so nginx
// never reads a half-written file.
func writeAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".upstream-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after a successful rename
	_, werr := f.Write(b)
	if cerr := f.Chmod(0o644); werr == nil { // CreateTemp makes 0600; nginx runs as another user
		werr = cerr
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	return os.Rename(f.Name(), path)
}
