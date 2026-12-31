package nginxswitch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// fakeExec records commands and answers from a script keyed by call number (0-based).
type fakeExec struct {
	calls []string
	errs  map[int]error
}

func (f *fakeExec) Exec(container string, cmd ...string) (string, error) {
	n := len(f.calls)
	f.calls = append(f.calls, container+": "+strings.Join(cmd, " "))
	return "", f.errs[n]
}

var exit1 = fmt.Errorf("%w 1", ErrExit)

func setup(t *testing.T, errs map[int]error) (*Switch, *fakeExec, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "active-upstream.conf")
	if err := os.WriteFile(path, []byte(Render("bg-inst-blue-001")), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := &fakeExec{errs: errs}
	return &Switch{Dir: dir, Nginx: "bg-nginx", Exec: ex}, ex, path
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Test 27.
func TestRender(t *testing.T) {
	want := "upstream application { server bg-inst-green-002:8000; }\n"
	if got := Render("bg-inst-green-002"); got != want {
		t.Fatalf("%q", got)
	}
}

func TestPointWritesTestsAndReloads(t *testing.T) {
	s, ex, path := setup(t, nil)
	if err := s.Point("bg-inst-green-002"); err != nil {
		t.Fatal(err)
	}
	if read(t, path) != Render("bg-inst-green-002") {
		t.Fatal(read(t, path))
	}
	if want := []string{"bg-nginx: nginx -t", "bg-nginx: nginx -s reload"}; !reflect.DeepEqual(ex.calls, want) {
		t.Fatalf("%v", ex.calls)
	}
	if e, _ := os.ReadDir(filepath.Dir(path)); len(e) != 1 {
		t.Fatalf("temp file left behind: %v", e)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

// Test 28: a rejected file is replaced by the previous one and nginx reloads it.
func TestRejectedFileIsRestored(t *testing.T) {
	cases := map[string]map[int]error{
		"nginx -t fails": {0: exit1}, // calls: -t, reload of the restored file
		"reload fails":   {1: exit1}, // calls: -t, reload (fails), reload of the restored file
	}
	for name, errs := range cases {
		t.Run(name, func(t *testing.T) {
			s, ex, path := setup(t, errs)
			if err := s.Point("bg-inst-green-002"); err == nil || !errors.Is(err, ErrExit) {
				t.Fatalf("want exit error, got %v", err)
			}
			if got := read(t, path); got != Render("bg-inst-blue-001") {
				t.Fatalf("previous file not restored: %q", got)
			}
			last := ex.calls[len(ex.calls)-1]
			if last != "bg-nginx: nginx -s reload" {
				t.Fatalf("no reload after restore: %v", ex.calls)
			}
		})
	}
}

// First start: nginx does not exist yet, so only the file is written.
func TestNginxNotRunningOnlyWrites(t *testing.T) {
	s, ex, path := setup(t, map[int]error{0: ErrNotRunning})
	if err := s.Point("bg-inst-green-002"); err != nil {
		t.Fatal(err)
	}
	if read(t, path) != Render("bg-inst-green-002") || len(ex.calls) != 1 {
		t.Fatalf("%q %v", read(t, path), ex.calls)
	}
}

// Any failure except "nginx not running" restores the previous file, even when the exec itself
// failed: we cannot know what nginx loaded.
func TestExecFailureRestoresFile(t *testing.T) {
	s, ex, path := setup(t, map[int]error{0: errors.New("docker daemon unreachable")})
	if err := s.Point("bg-inst-green-002"); err == nil {
		t.Fatal("want error")
	}
	if read(t, path) != Render("bg-inst-blue-001") || len(ex.calls) != 2 || ex.calls[1] != "bg-nginx: nginx -s reload" {
		t.Fatalf("%q %v", read(t, path), ex.calls)
	}
}

func TestFirstEverPointWithoutPreviousFile(t *testing.T) {
	dir := t.TempDir()
	s := &Switch{Dir: dir, Nginx: "bg-nginx", Exec: &fakeExec{errs: map[int]error{0: ErrNotRunning}}}
	if err := s.Point("bg-inst-blue-001"); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dir, "active-upstream.conf")) != Render("bg-inst-blue-001") {
		t.Fatal("not written")
	}
}
