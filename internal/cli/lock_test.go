package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"testing"

	"github.com/jbuffin/admiral/internal/home"
)

const lockExitEnv = "ADMIRAL_TEST_LOCK_EXIT"

// TestHelperExits is the locked command, and does nothing in a normal run.
func TestHelperExits(t *testing.T) {
	if code, err := strconv.Atoi(os.Getenv(lockExitEnv)); err == nil {
		os.Exit(code)
	}
}

func TestLockReportsTheCommandsExitCode(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/ships" {
			_ = json.NewEncoder(w).Encode(map[string]any{"home": home.ID(dir)})
			return
		}
		_, _ = w.Write([]byte(`{"held":true}` + "\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	at, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{0, 7} {
		t.Setenv(lockExitEnv, strconv.Itoa(want))
		var out bytes.Buffer
		err := Lock([]string{"--port", at.Port(), "build", "--", os.Args[0], "-test.run=^TestHelperExits$"}, IO{Out: &out, Err: &out})
		got := 0
		var exit *ExitError
		if errors.As(err, &exit) {
			got = exit.Code
		} else if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("admiral lock exit code = %d, want the command's %d (output %q)", got, want, out.String())
		}
	}
}
