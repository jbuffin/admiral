package cli

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// refusals makes the CLI read a 401 as it does on Windows, or as it does elsewhere.
func refusals(t *testing.T, on bool) {
	t.Helper()
	was := serverRefuses
	serverRefuses = on
	t.Cleanup(func() { serverRefuses = was })
}

func refusingServer(t *testing.T) (port string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	_, port, _ = net.SplitHostPort(srv.Listener.Addr().String())
	return port
}

func TestARefusedProgramIsToldSoNotThatNoAdmiralRuns(t *testing.T) {
	t.Setenv("ADMIRAL_HOME", t.TempDir())
	refusals(t, true)
	port := refusingServer(t)

	for name, c := range map[string]struct {
		fn   func([]string, IO) error
		args []string
	}{
		"devices":                             {Devices, []string{"--port", port}},
		"ships, which else reads them itself": {Ships, []string{"--port", port}},
	} {
		_, err := run(c.fn, c.args...)
		if err == nil || !strings.Contains(err.Error(), "likely doesn't trust this program") || !strings.Contains(err.Error(), "Try again") || !strings.Contains(err.Error(), "outside the sandbox") {
			t.Errorf("%s: err = %v, want it to say Admiral doesn't trust the program", name, err)
		}
	}
}

func TestOffWindowsA401ReadsAsNoRunningAdmiral(t *testing.T) {
	t.Setenv("ADMIRAL_HOME", t.TempDir())
	refusals(t, false)
	port := refusingServer(t)

	if _, err := run(Devices, "--port", port); err == nil || err.Error() != "no running Admiral for this home on port "+port {
		t.Errorf("err = %v, want no running Admiral", err)
	}
}
