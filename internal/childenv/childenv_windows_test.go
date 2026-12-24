package childenv_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/config"
)

func lookup(env []string, name string) (string, bool) {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

func serve(t *testing.T) {
	t.Helper()
	restore, err := childenv.Serve()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
}

func TestAServersChildrenGetWindowsOwnBlock(t *testing.T) {
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("ADMIRAL_HOME", t.TempDir())
	serve(t)
	env := childenv.Base()
	if v, ok := lookup(env, "CLAUDECODE"); ok {
		t.Errorf("a child inherits CLAUDECODE=%s from the server's process", v)
	}
	for _, name := range []string{"SystemRoot", "USERPROFILE", "Path", "ADMIRAL_HOME"} {
		if _, ok := lookup(env, name); !ok {
			t.Errorf("a child gets no %s", name)
		}
	}
}

// The user's Path is left alone: a variable of the test's own shows the registry is read again.
func TestAVariableAddedToTheRegistryReachesTheNextChild(t *testing.T) {
	name := "ADMIRAL_TEST_LATE_" + strconv.Itoa(os.Getpid())
	serve(t)
	if slices.ContainsFunc(childenv.Base(), func(kv string) bool { return strings.HasPrefix(kv, name+"=") }) {
		t.Fatalf("%s is set before the test adds it", name)
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, "Environment", registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := key.DeleteValue(name); err != nil {
			t.Error(err)
		}
		key.Close()
	})
	if err := key.SetStringValue(name, "late"); err != nil {
		t.Fatal(err)
	}
	if v, ok := lookup(childenv.Base(), name); !ok || v != "late" {
		t.Errorf("%s = %q, %v; want the value added to the registry", name, v, ok)
	}
}

// A test killed midway would leave the user's Path changed, so only a throwaway account opts in.
func TestAToolInstalledIntoTheUsersPathAfterTheStartIsFound(t *testing.T) {
	if os.Getenv("ADMIRAL_TEST_WRITES_USER_PATH") != "1" {
		t.Skip("writes the user's Path: set ADMIRAL_TEST_WRITES_USER_PATH=1 on a throwaway account")
	}
	name := "admiral-late-tool-" + strconv.Itoa(os.Getpid())
	serve(t)
	harness := config.Harness{Name: "claude", Executable: name}
	if p, ok := harness.Resolve(); ok {
		t.Fatalf("%s is found before the test installs it: %s", name, p)
	}

	dir := t.TempDir()
	want := childenvtest.Program(t, dir, name)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	old, kind, err := key.GetStringValue("Path")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		t.Fatal(err)
	}
	had := err == nil
	t.Cleanup(func() {
		defer key.Close()
		var err error
		switch {
		case !had:
			err = key.DeleteValue("Path")
		case kind == registry.EXPAND_SZ:
			err = key.SetExpandStringValue("Path", old)
		default:
			err = key.SetStringValue("Path", old)
		}
		if err != nil {
			t.Error(err)
		}
	})
	added := dir
	if old != "" {
		added = strings.TrimRight(old, ";") + ";" + dir
	}
	if err := key.SetExpandStringValue("Path", added); err != nil {
		t.Fatal(err)
	}

	if got, err := childenv.Find("windows", name, childenv.Base(), nil); err != nil || !strings.EqualFold(filepath.Clean(got), want) {
		t.Errorf("Find = %q, %v; want %s", got, err, want)
	}
	if got, ok := harness.Resolve(); !ok || !strings.EqualFold(filepath.Clean(got), want) {
		t.Errorf("Resolve = %q, %v; want %s", got, ok, want)
	}
}
