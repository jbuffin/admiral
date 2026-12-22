package childenv_test

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/jbuffin/admiral/internal/childenv"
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
