// Listing and adding a station whose tailnet name this computer cannot look up.
package auth_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
	"github.com/jbuffin/admiral/internal/tailscale"
	"github.com/jbuffin/admiral/internal/testnet"
)

const lookupReason = "can't look up " + aDNS + " · check Tailscale on this computer"

func noLookup(context.Context, string, string) (net.Conn, error) {
	return nil, &tailscale.LookupError{Name: aDNS}
}

// byAddress is station B whose only way to station A is its dial: A's URL drops every connection.
func byAddress(t *testing.T) *adder {
	t.Helper()
	b := newAdder(t)
	srv := httptest.NewServer(b.other)
	t.Cleanup(srv.Close)
	dead := testnet.DroppedURL(t)
	b.rig = b.open(t, t.TempDir(), auth.WithWhois(b.net.whois),
		auth.WithPeerURL(func(string) string { return dead }),
		auth.WithDial(func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(srv.URL, "http://"))
		}))
	return b
}

func TestTheStationListSaysAStationCannotBeLookedUp(t *testing.T) {
	p := newStatusRig(t, auth.WithDial(noLookup))
	if got := p.b(); got.Online || got.Reason != lookupReason {
		t.Errorf("listed online %t with reason %q, want offline with %q", got.Online, got.Reason, lookupReason)
	}
}

func TestDiscoveredOffersAComputerReachedByAddress(t *testing.T) {
	b := byAddress(t)
	var out struct {
		Discovered []discovered `json:"discovered"`
	}
	rec := b.local("GET", "/api/stations/discovered", "")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Discovered) != 1 ||
		out.Discovered[0].DNSName != aDNS || !out.Discovered[0].OK {
		t.Errorf("discovered: %d %s, want %s offered as OK", rec.Code, rec.Body, aDNS)
	}
}

func TestAddStationPairsAComputerReachedByAddress(t *testing.T) {
	b := byAddress(t)
	b.wantAdded(b.add("station-a"))
}

// wantLookupRefusal checks that the refusal gives the lookup reason and not the request's whole error.
func (b *adder) wantLookupRefusal(rec *httptest.ResponseRecorder) {
	b.t.Helper()
	b.wantRefused(rec)
	if got := errorText(b.t, rec); got != lookupReason {
		b.t.Errorf("error %q, want %q", got, lookupReason)
	}
}

func (b *adder) wantRefused(rec *httptest.ResponseRecorder) {
	b.t.Helper()
	if rec.Code < 400 {
		b.t.Errorf("status %d %s, want a refusal", rec.Code, rec.Body)
	}
	if l, _ := b.stations(); len(l.Stations) != 0 {
		b.t.Errorf("a refused add left a record: %+v", l.Stations)
	}
}

func TestAddStationSaysAComputerCannotBeLookedUp(t *testing.T) {
	b := newAdder(t)
	b.rig = b.open(t, t.TempDir(), auth.WithWhois(b.net.whois), auth.WithDial(noLookup))
	b.wantLookupRefusal(b.add("station-a"))
	b.wantNeverRedeemed()
}

func TestAddStationSaysTheLookupFailedWhenItDoesSoBeforeTheCodeIsSent(t *testing.T) {
	b := newAdder(t)
	b.rig = b.open(t, t.TempDir(), auth.WithWhois(b.net.whois),
		// Lookup works until station A has answered the version check.
		auth.WithDial(func(ctx context.Context, network, addr string) (net.Conn, error) {
			if len(b.other.requests("/api/v1/version")) > 0 {
				return noLookup(ctx, network, addr)
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}))
	b.wantLookupRefusal(b.add("station-a"))
	b.wantNeverRedeemed()
}

func TestAStationsLoadSaysItCannotBeLookedUp(t *testing.T) {
	p := newStatusRig(t, auth.WithDial(noLookup))
	rec := p.relay()
	if got := errorText(t, rec); rec.Code != http.StatusBadGateway || got != lookupReason {
		t.Errorf("load: %d %q, want 502 %q", rec.Code, got, lookupReason)
	}
}
