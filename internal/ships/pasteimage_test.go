package ships_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/ships"
)

func TestAPasteImageRefusalDoesNotSendAnUnrecognizedBrowserToLocalhost(t *testing.T) {
	mux := http.NewServeMux()
	(&ships.Service{}).Routes(mux)
	refusal := func(remote string) string {
		r := httptest.NewRequest("POST", "/api/ships/s/paste-image", nil)
		r.RemoteAddr, r.Host = remote, "127.0.0.1:7420"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r.WithContext(auth.WithCaller(r.Context(), auth.Known(false))))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("from %s: %d, want 403", remote, rec.Code)
		}
		return rec.Body.String()
	}
	if got := refusal("192.168.1.20:5000"); !strings.Contains(got, "localhost") {
		t.Errorf("from the LAN: %q, want it to say to open localhost", got)
	}
	if got := refusal("127.0.0.1:5000"); strings.Contains(got, "localhost") || !strings.Contains(got, "recognize this browser") {
		t.Errorf("from this computer: %q, want it to say the browser isn't recognized", got)
	}
}
