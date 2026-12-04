package relay_test

import (
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/relay"
)

// Admiral puts both on one mux, which panics at startup on two patterns that conflict.
func TestTheRelaysRoutesRegisterBesideAuths(t *testing.T) {
	mux := http.NewServeMux()
	(&auth.Auth{}).Routes(mux)
	(&relay.Relay{}).Routes(mux)
}
