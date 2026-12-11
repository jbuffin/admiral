package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// holdPort is a stranger on addr that answers 404 to everything, the way another suite's server would.
func holdPort(t *testing.T, addr string) {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.NotFoundHandler()}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
}

// firstDraws makes the harness's next draws return these ports, as if another process took each one between the
// draw and Admiral's bind; later draws are real. It returns how many of them are still undrawn. It swaps a package
// global, so a test that uses it must not be t.Parallel.
func firstDraws(t *testing.T, ports ...string) (undrawn func() int) {
	t.Helper()
	real := drawPort
	left := ports
	drawPort = func(t *testing.T) string {
		if len(left) > 0 {
			p := left[0]
			left = left[1:]
			return p
		}
		return real(t)
	}
	t.Cleanup(func() { drawPort = real })
	return func() int { return len(left) }
}

// freePortUnreserved is a real free port the harness has not recorded.
func freePortUnreserved(t *testing.T) string {
	t.Helper()
	for {
		port := drawPort(t)
		portsMu.Lock()
		recorded := ports[port]
		portsMu.Unlock()
		if !recorded {
			return port
		}
	}
}

// A stranger can take a drawn port before Admiral binds it, so each start must move off a port a stranger holds on
// loopback and answer as itself on its own port.
func TestHarnessStartsMoveOffAPortAStrangerTook(t *testing.T) {
	movesOff := func(t *testing.T, start func(t *testing.T) *instance) {
		t.Helper()
		held := freePortUnreserved(t)
		holdPort(t, "127.0.0.1:"+held)
		undrawn := firstDraws(t, held)
		in := start(t)
		if undrawn() != 0 {
			t.Fatalf("the start never drew the held port %s", held)
		}
		if in.Port == held {
			t.Fatalf("Admiral is on the held port %s", held)
		}
		resp, err := http.Get(in.LocalURL + "/api/ships")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s/api/ships = %d, want 200: a stranger answers where Admiral should", in.LocalURL, resp.StatusCode)
		}
	}
	t.Run("loopback", func(t *testing.T) {
		movesOff(t, func(t *testing.T) *instance { return startAdmiral(t, newHome(t), "127.0.0.1:0") })
	})
	t.Run("LAN", func(t *testing.T) { movesOff(t, startLAN) })
	t.Run("world", func(t *testing.T) {
		movesOff(t, func(t *testing.T) *instance { return newWorld(t).start().instance })
	})
	t.Run("world LAN", func(t *testing.T) {
		movesOff(t, func(t *testing.T) *instance { return newWorld(t).startLAN(t).instance })
	})
}

// Between a Stop and the Restart that binds the same port again, the kernel hands a port from its ephemeral range to
// whichever socket in any test asks for host:0 next. An Admiral's port must come from outside that range.
func TestHarnessARestartsPortIsNoneTheKernelHandsOut(t *testing.T) {
	t.Parallel()
	first, last := ephemeralRange(t)
	in := startAdmiral(t, newHome(t), "127.0.0.1:0")
	again := in.Restart(t)
	if p, _ := strconv.Atoi(again.Port); p >= first && p <= last {
		t.Fatalf("Admiral restarted on %d, inside the kernel's ephemeral range %d to %d", p, first, last)
	}
}

func ephemeralRange(t *testing.T) (first, last int) {
	t.Helper()
	read := func(name string) int {
		out, err := exec.Command("sysctl", "-n", name).Output()
		if err != nil {
			t.Fatalf("sysctl %s: %v", name, err)
		}
		n, err := strconv.Atoi(strings.Join(strings.Fields(string(out)), " "))
		if err != nil {
			t.Fatalf("sysctl %s = %q", name, out)
		}
		return n
	}
	if runtime.GOOS == "darwin" {
		return read("net.inet.ip.portrange.first"), read("net.inet.ip.portrange.last")
	}
	b, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Fields(string(b))
	first, _ = strconv.Atoi(f[0])
	last, _ = strconv.Atoi(f[1])
	return first, last
}

// A port that is known before the start can be taken first. loopbackOwner must call another server a stranger and a broken answer unclear.
func TestHarnessLoopbackOwnerTellsAStrangerFromTheAdmiral(t *testing.T) {
	in := startAdmiral(t, newHome(t), "127.0.0.1:0")
	if owned, unclear := loopbackOwner(in); !owned || unclear != "" {
		t.Fatalf("the Admiral itself: owned %v, unclear %q", owned, unclear)
	}
	at := func(h http.HandlerFunc) *instance {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return &instance{Home: in.Home, LocalURL: srv.URL}
	}
	for _, c := range []struct {
		name     string
		h        http.HandlerFunc
		stranger bool
	}{
		{"404", http.NotFound, true},
		{"another home", func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{"home": "0000"})
		}, true},
		{"not JSON", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>")) }, true},
		{"500", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) }, false},
	} {
		owned, unclear := loopbackOwner(at(c.h))
		if owned || (unclear == "") != c.stranger {
			t.Errorf("%s: owned %v, unclear %q; want not owned and a stranger=%v", c.name, owned, unclear, c.stranger)
		}
	}
	dead := &instance{Home: in.Home, LocalURL: "http://127.0.0.1:" + freePort(t)}
	if owned, unclear := loopbackOwner(dead); owned || unclear == "" {
		t.Errorf("nothing listening: owned %v, unclear %q; want unclear", owned, unclear)
	}
}

// The tailscale rig starts Admiral on its own port, outside startWithRetry; it too must end up with an Admiral that
// owns the port, and its serve config must follow the port it moved to.
func TestHarnessTailscaleRigMovesOffAPortAStrangerTook(t *testing.T) {
	taken := freePortUnreserved(t)
	holdPort(t, "127.0.0.1:"+taken)
	firstDraws(t, taken)
	r := newTSRig(t)
	if r.port != taken {
		t.Fatalf("rig drew %s, want the held %s", r.port, taken)
	}
	p := r.start(false, false)
	if p.Port == taken {
		t.Fatalf("rig kept the held port %s", taken)
	}
	resp, err := http.Get(p.LocalURL + "/api/ships")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || r.port != p.Port {
		t.Fatalf("status %d, rig port %s, Admiral port %s", resp.StatusCode, r.port, p.Port)
	}
	if got := r.serveProxy(); got != "http://127.0.0.1:"+r.port {
		t.Fatalf("serve.json proxies to %q, want http://127.0.0.1:%s", got, r.port)
	}
}

// serveProxy is the proxy target of the root handler in the rig's serve config.
func (r *tsRig) serveProxy() string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, "serve.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	var cfg struct {
		Web map[string]struct {
			Handlers map[string]struct{ Proxy string }
		}
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		r.t.Fatal(err)
	}
	return cfg.Web[tsHostPort(443)].Handlers["/"].Proxy
}

// tmuxOnPattern matches a tmux command line that names sock, as given or with its folder's symlinks resolved
// (/tmp is /private/tmp on macOS, and tmux keeps the path it was started with).
func tmuxOnPattern(sock string) string {
	forms := []string{regexp.QuoteMeta(sock)}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(sock)); err == nil {
		if real := filepath.Join(dir, filepath.Base(sock)); real != sock {
			forms = append(forms, regexp.QuoteMeta(real))
		}
	}
	return "-S (" + strings.Join(forms, "|") + ")( |$)"
}

// tmuxOn lists the pids of tmux processes whose command line names sock: the server, and a client that
// has not yet forked it.
func tmuxOn(sock string) string {
	out, _ := exec.Command("pgrep", "-f", "--", tmuxOnPattern(sock)).Output()
	return strings.TrimSpace(string(out))
}

// Admiral's control client starts the tmux server, and a client still starting when Admiral exits forks it after
// the socket has stopped answering. killTmux must outlast that, or the server outlives the home.
func TestHarnessKillTmuxEndsAServerAClientIsStillStarting(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("/tmp", "adm")
	if err != nil {
		t.Fatal(err)
	}
	leash(t, dir)
	sock := filepath.Join(dir, "tmux.sock")
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	started := filepath.Join(real, "tmux.sock") // the form a world's Admiral passes to tmux
	t.Cleanup(func() {
		_ = exec.Command("pkill", "-9", "-f", "--", tmuxOnPattern(sock)).Run()
		_ = os.RemoveAll(dir)
	})
	for i := 0; i < 5; i++ {
		cmd := exec.Command("tmux", "-f", "/dev/null", "-S", started, "-u", "-C", "new-session", "-A", "-s", "_admiral", "tail", "-f", "/dev/null")
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_ = in.Close()
		killTmux(sock)
		_ = cmd.Wait()
		holdClean(t, 300*time.Millisecond, func() string {
			// Searched by the exact form the client was started with, not by killTmux's own pattern.
			out, _ := exec.Command("pgrep", "-f", "--", "-S "+regexp.QuoteMeta(started)+"( |$)").Output()
			if p := strings.TrimSpace(string(out)); p != "" {
				return "tmux server started after killTmux returned (pids " + strings.ReplaceAll(p, "\n", ",") + ") on try " + strconv.Itoa(i)
			}
			return ""
		})
	}
}
