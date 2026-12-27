package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
)

// On Windows a connection nobody checked is refused, so a 200 shows the lookup is wired into the server.
func TestTheServerTrustsARequestFromItsOwnUser(t *testing.T) {
	a, err := auth.New(t.TempDir(), "7420")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(a.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})))
	checkLocalCallers(srv.Config)
	srv.Start()
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/api/ships")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status %d, want 200", resp.StatusCode)
	}
}
