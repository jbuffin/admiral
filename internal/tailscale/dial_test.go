// Reaching a station by its tailnet name when name lookup fails.
package tailscale

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
)

const (
	stationName  = "station-a.tailnet.ts.net"
	lookupReason = "can't look up " + stationName + " · check Tailscale on this computer"
)

var errRefused = errors.New("connection refused")

func failingLookup(context.Context, string) ([]string, error) {
	return nil, &net.DNSError{Err: "no such host", Name: stationName, IsNotFound: true}
}

func listing(ips ...string) func(context.Context) ([]Peer, error) {
	return func(context.Context) ([]Peer, error) {
		return []Peer{{DNSName: stationName, IPs: ips, Online: true}}, nil
	}
}

// addresses is an address dial that records each address and connects the ones open accepts.
type addresses struct {
	dialed []string
	open   func(ctx context.Context, addr string) error
}

func (a *addresses) dial(ctx context.Context, _, addr string) (net.Conn, error) {
	a.dialed = append(a.dialed, addr)
	if a.open != nil {
		if err := a.open(ctx, addr); err != nil {
			return nil, err
		}
	}
	c, other := net.Pipe()
	_ = other.Close()
	return c, nil
}

// hang stands in for a step that never answers.
func hang(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }

func dial(ctx context.Context, d *Dialer, addr string) error {
	c, err := d.DialContext(ctx, "tcp", addr)
	if err == nil {
		_ = c.Close()
	}
	return err
}

type seenTLS struct{ serverName, host string }

// tlsStation serves HTTP and WebSocket on loopback with a certificate for certName only.
func tlsStation(t *testing.T, certName string) (port string, roots *x509.CertPool, seen chan seenTLS) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{certName},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots = x509.NewCertPool()
	roots.AddCert(cert)
	seen = make(chan seenTLS, 4)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- seenTLS{r.TLS.ServerName, r.Host}
		if r.Header.Get("Upgrade") == "" {
			_, _ = io.WriteString(w, "station")
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = c.Write(r.Context(), websocket.MessageText, []byte("station"))
		_, _, _ = c.Read(r.Context())
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	// A refused certificate is logged by the server, which is what that test wants.
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	_, port, err = net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return port, roots, seen
}

func stationHTTP(t *testing.T, d *Dialer, roots *x509.CertPool) *http.Client {
	tr := &http.Transport{DialContext: d.DialContext, TLSClientConfig: &tls.Config{RootCAs: roots}, ForceAttemptHTTP2: true}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr}
}

func getBody(ctx context.Context, c *http.Client, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	res, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	return string(b), err
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestARequestReachesAListedStationByItsNameWhenLookupFails(t *testing.T) {
	port, roots, seen := tlsStation(t, stationName)
	d := &Dialer{Lookup: failingLookup, Peers: listing("127.0.0.1")}
	body, err := getBody(testContext(t), stationHTTP(t, d, roots), "https://"+stationName+":"+port+"/")
	if err != nil || body != "station" {
		t.Fatalf("GET: %q, %v, want the station's answer", body, err)
	}
	if got, want := <-seen, (seenTLS{stationName, stationName + ":" + port}); got != want {
		t.Errorf("the station saw TLS name and Host %+v, want %+v", got, want)
	}
}

func TestAWebSocketReachesAListedStationByItsNameWhenLookupFails(t *testing.T) {
	port, roots, seen := tlsStation(t, stationName)
	d := &Dialer{Lookup: failingLookup, Peers: listing("127.0.0.1")}
	ctx := testContext(t)
	c, _, err := websocket.Dial(ctx, "wss://"+stationName+":"+port+"/", &websocket.DialOptions{HTTPClient: stationHTTP(t, d, roots)})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer c.CloseNow()
	if _, msg, err := c.Read(ctx); err != nil || string(msg) != "station" {
		t.Fatalf("read %q, %v, want the station's message", msg, err)
	}
	if got, want := <-seen, (seenTLS{stationName, stationName + ":" + port}); got != want {
		t.Errorf("the station saw TLS name and Host %+v, want %+v", got, want)
	}
}

func TestACertificateForAnotherNameIsRefused(t *testing.T) {
	port, roots, _ := tlsStation(t, "other.tailnet.ts.net")
	d := &Dialer{Lookup: failingLookup, Peers: listing("127.0.0.1")}
	_, err := getBody(testContext(t), stationHTTP(t, d, roots), "https://"+stationName+":"+port+"/")
	var wrongName x509.HostnameError
	if !errors.As(err, &wrongName) {
		t.Fatalf("GET: %v, want the certificate refused for its name", err)
	}
}

func TestTailscaleStatusIsNotReadWhenLookupWorks(t *testing.T) {
	a := &addresses{}
	d := &Dialer{
		Lookup: func(context.Context, string) ([]string, error) { return []string{"100.64.0.11"}, nil },
		Peers: func(context.Context) ([]Peer, error) {
			t.Error("tailscale status was read")
			return nil, nil
		},
		Dial: a.dial,
	}
	if err := dial(testContext(t), d, stationName+":443"); err != nil || len(a.dialed) != 1 {
		t.Fatalf("dial: %v, dialed %q, want one connection", err, a.dialed)
	}
}

// A second lookup inside the dial would have no limit and no fallback.
func TestTheNameIsLookedUpOnceAndItsAddressDialed(t *testing.T) {
	a := &addresses{}
	d := &Dialer{Dial: a.dial,
		Lookup: func(context.Context, string) ([]string, error) { return []string{"100.64.0.11"}, nil }}
	if err := dial(testContext(t), d, stationName+":443"); err != nil || !slices.Equal(a.dialed, []string{"100.64.0.11:443"}) {
		t.Fatalf("dial: %v, dialed %q, want the looked-up address", err, a.dialed)
	}
}

func TestASlowAddressIsDialedAgainWhenTheLastOneFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := &addresses{}
		// The first is refused, the second answers only after three seconds, the last is refused.
		a.open = func(ctx context.Context, addr string) error {
			if addr != "100.64.0.12:443" {
				return errRefused
			}
			select {
			case <-time.After(3 * time.Second):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		d := &Dialer{Lookup: failingLookup, Peers: listing("100.64.0.11", "100.64.0.12", "100.64.0.13"), Dial: a.dial}
		err := dial(t.Context(), d, stationName+":443")
		want := []string{"100.64.0.11:443", "100.64.0.12:443", "100.64.0.13:443", "100.64.0.12:443"}
		if err != nil || !slices.Equal(a.dialed, want) {
			t.Fatalf("dial: %v, dialed %q, want %q", err, a.dialed, want)
		}
	})
}

func TestAnIPAddressNeedsNeitherLookupNorStatus(t *testing.T) {
	for _, addr := range []string{"100.64.0.11:443", "[fd7a:115c:a1e0::11]:443"} {
		t.Run(addr, func(t *testing.T) {
			a := &addresses{}
			d := &Dialer{
				Lookup: func(context.Context, string) ([]string, error) {
					t.Error("an IP address was looked up")
					return nil, errRefused
				},
				Peers: func(context.Context) ([]Peer, error) {
					t.Error("tailscale status was read")
					return nil, nil
				},
				Dial: a.dial,
			}
			if err := dial(testContext(t), d, addr); err != nil || !slices.Equal(a.dialed, []string{addr}) {
				t.Fatalf("dial: %v, dialed %q, want %q", err, a.dialed, addr)
			}
		})
	}
}

func TestAPeerIsMatchedByItsWholeDNSNameIgnoringCaseAndATrailingDot(t *testing.T) {
	for _, host := range []string{"Station-A.Tailnet.TS.net", stationName + "."} {
		t.Run(host, func(t *testing.T) {
			a := &addresses{}
			d := &Dialer{Lookup: failingLookup, Peers: listing("100.64.0.11"), Dial: a.dial}
			if err := dial(testContext(t), d, host+":443"); err != nil || !slices.Equal(a.dialed, []string{"100.64.0.11:443"}) {
				t.Fatalf("dial: %v, dialed %q, want the peer's address", err, a.dialed)
			}
		})
	}
}

func TestANameNoPeerHasIsALookupError(t *testing.T) {
	for name, peers := range map[string]func(context.Context) ([]Peer, error){
		"no peers": func(context.Context) ([]Peer, error) { return nil, nil },
		"only near names": func(context.Context) ([]Peer, error) {
			return []Peer{
				{DNSName: "station-a", HostName: stationName, IPs: []string{"100.64.0.12"}},
				{DNSName: stationName + ".example", IPs: []string{"100.64.0.13"}},
				{DNSName: "x" + stationName, IPs: []string{"100.64.0.14"}},
			}, nil
		},
		"status unreadable": func(context.Context) ([]Peer, error) { return nil, errors.New("tailscale is stopped") },
	} {
		t.Run(name, func(t *testing.T) {
			a := &addresses{}
			err := dial(testContext(t), &Dialer{Lookup: failingLookup, Peers: peers, Dial: a.dial}, stationName+":443")
			var lookup *LookupError
			if !errors.As(err, &lookup) || lookup.Name != stationName || err.Error() != lookupReason {
				t.Errorf("dial: %v, want %q", err, lookupReason)
			}
			if len(a.dialed) != 0 {
				t.Errorf("dialed %q, want nothing", a.dialed)
			}
		})
	}
}

func TestALookupErrorIsFoundThroughAnHTTPRequestAndAWebSocketDial(t *testing.T) {
	d := &Dialer{Lookup: failingLookup, Peers: func(context.Context) ([]Peer, error) { return nil, nil }}
	for name, call := range map[string]func(context.Context, *http.Client) error{
		"request": func(ctx context.Context, c *http.Client) error {
			_, err := getBody(ctx, c, "https://"+stationName+"/")
			return err
		},
		"websocket": func(ctx context.Context, c *http.Client) error {
			conn, _, err := websocket.Dial(ctx, "wss://"+stationName+"/", &websocket.DialOptions{HTTPClient: c})
			if err == nil {
				_ = conn.CloseNow()
			}
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := call(testContext(t), stationHTTP(t, d, nil))
			var lookup *LookupError
			if !errors.As(err, &lookup) || lookup.Name != stationName {
				t.Errorf("error %v, want a LookupError naming %s", err, stationName)
			}
		})
	}
}

func TestALookupErrorIsNotATimeoutEvenWhenNameLookupTimedOut(t *testing.T) {
	d := &Dialer{
		Lookup: func(context.Context, string) ([]string, error) {
			return nil, &net.DNSError{Err: "i/o timeout", Name: stationName, IsTimeout: true}
		},
		Peers: func(context.Context) ([]Peer, error) { return nil, nil },
	}
	err := dial(testContext(t), d, stationName+":443")
	var lookup *LookupError
	if !errors.As(err, &lookup) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("dial: %v, want a LookupError that is no deadline", err)
	}
}

func TestAPeersAddressesAreTriedInOrderIncludingIPv6(t *testing.T) {
	a := &addresses{open: func(_ context.Context, addr string) error {
		if addr == "100.64.0.11:443" {
			return errRefused
		}
		return nil
	}}
	d := &Dialer{Lookup: failingLookup, Peers: listing("100.64.0.11", "fd7a:115c:a1e0::11"), Dial: a.dial}
	err := dial(testContext(t), d, stationName+":443")
	if want := []string{"100.64.0.11:443", "[fd7a:115c:a1e0::11]:443"}; err != nil || !slices.Equal(a.dialed, want) {
		t.Fatalf("dial: %v, dialed %q, want %q", err, a.dialed, want)
	}
}

func TestAStationsChangedAddressIsUsedOnTheNextCall(t *testing.T) {
	a, ip := &addresses{}, "100.64.0.11"
	d := &Dialer{Lookup: failingLookup, Dial: a.dial,
		Peers: func(ctx context.Context) ([]Peer, error) { return listing(ip)(ctx) }}
	for _, next := range []string{"100.64.0.11", "100.64.0.99"} {
		ip = next
		if err := dial(testContext(t), d, stationName+":443"); err != nil {
			t.Fatalf("dial: %v", err)
		}
	}
	if want := []string{"100.64.0.11:443", "100.64.0.99:443"}; !slices.Equal(a.dialed, want) {
		t.Errorf("dialed %q, want %q", a.dialed, want)
	}
}

func TestAListedStationThatRefusesTheConnectionIsNoLookupError(t *testing.T) {
	a := &addresses{open: func(context.Context, string) error { return errRefused }}
	d := &Dialer{Lookup: failingLookup, Peers: listing("100.64.0.11"), Dial: a.dial}
	err := dial(testContext(t), d, stationName+":443")
	var lookup *LookupError
	if !errors.Is(err, errRefused) || errors.As(err, &lookup) {
		t.Errorf("dial: %v, want the address's own error", err)
	}
}

func TestARefusedConnectionAfterAWorkingLookupReadsNoStatus(t *testing.T) {
	a := &addresses{open: func(context.Context, string) error { return errRefused }}
	d := &Dialer{
		Lookup: func(context.Context, string) ([]string, error) { return []string{"100.64.0.11"}, nil },
		Peers: func(context.Context) ([]Peer, error) {
			t.Error("tailscale status was read")
			return nil, nil
		},
		Dial: a.dial,
	}
	err := dial(testContext(t), d, stationName+":443")
	var lookup *LookupError
	if !errors.Is(err, errRefused) || errors.As(err, &lookup) {
		t.Errorf("dial: %v, want the address's own error", err)
	}
}

// The limits are tested on a fake clock, with no real socket inside the bubble.

func TestANameLookupOverOneSecondCountsAsFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, start := &addresses{}, time.Now()
		d := &Dialer{
			Lookup: func(ctx context.Context, _ string) ([]string, error) { return nil, hang(ctx) },
			Peers:  listing("100.64.0.11"), Dial: a.dial,
		}
		err := dial(context.WithoutCancel(t.Context()), d, stationName+":443")
		if took := time.Since(start); err != nil || took != time.Second || !slices.Equal(a.dialed, []string{"100.64.0.11:443"}) {
			t.Errorf("dial: %v after %s, dialed %q, want the peer's address after 1s", err, took, a.dialed)
		}
	})
}

func TestACallThatEndsDuringNameLookupReadsNoStatus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &Dialer{
			Lookup: func(ctx context.Context, _ string) ([]string, error) { return nil, hang(ctx) },
			Peers: func(context.Context) ([]Peer, error) {
				t.Error("tailscale status was read")
				return nil, nil
			},
		}
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		err := dial(ctx, d, stationName+":443")
		var lookup *LookupError
		if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &lookup) {
			t.Errorf("dial: %v, want the call's own deadline", err)
		}
	})
}

func TestReadingTheStatusOverOneSecondIsALookupError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		d := &Dialer{Lookup: failingLookup,
			Peers: func(ctx context.Context) ([]Peer, error) { return nil, hang(ctx) }}
		err := dial(context.WithoutCancel(t.Context()), d, stationName+":443")
		var lookup *LookupError
		if took := time.Since(start); !errors.As(err, &lookup) || took != time.Second {
			t.Errorf("dial: %v after %s, want a LookupError after 1s", err, took)
		}
	})
}

func TestAnAddressThatHangsGivesWayToTheNextAfterOneSecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, start := &addresses{open: func(ctx context.Context, addr string) error {
			if addr == "100.64.0.11:443" {
				return hang(ctx)
			}
			return nil
		}}, time.Now()
		d := &Dialer{Lookup: failingLookup, Peers: listing("100.64.0.11", "100.64.0.12"), Dial: a.dial}
		err := dial(context.WithoutCancel(t.Context()), d, stationName+":443")
		if took := time.Since(start); err != nil || took != time.Second || len(a.dialed) != 2 {
			t.Errorf("dial: %v after %s, dialed %q, want the second address after 1s", err, took, a.dialed)
		}
	})
}

func TestTheLastAddressHasUntilTheCallEndsAndThenTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, start := &addresses{open: func(ctx context.Context, _ string) error { return hang(ctx) }}, time.Now()
		d := &Dialer{Lookup: failingLookup, Peers: listing("100.64.0.11", "100.64.0.12"), Dial: a.dial}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		err := dial(ctx, d, stationName+":443")
		var lookup *LookupError
		if took := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &lookup) || took != 10*time.Second || len(a.dialed) != 2 {
			t.Errorf("dial: %v after %s, dialed %q, want both addresses and a timeout at 10s", err, took, a.dialed)
		}
	})
}
