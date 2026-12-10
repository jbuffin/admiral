package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// runSet runs a host over the rig's home and gives its Set, and kills the fleet servers before the rig goes.
func runSet(t *testing.T, l *launcher.Launcher, home string) (sessionhost.SessionHost, *sessionhost.Set) {
	t.Helper()
	t.Cleanup(func() {
		socks, _ := filepath.Glob(filepath.Join(home, "tmux", "*.sock"))
		for _, sock := range socks {
			_ = exec.Command(l.Tmux, "-S", sock, "kill-server").Run()
		}
	})
	host, station := sessionhost.StartAt(l.Tmux, l.Socket, func() []string {
		var keys []string
		for _, f := range l.Config().Fleets {
			keys = append(keys, f.Key)
		}
		return keys
	})
	view, _, ok := sessionhost.TmuxServers(host)
	if !ok {
		t.Fatal("StartAt's host has no tmux servers")
	}
	set := view.(*sessionhost.Set)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go host.Run(ctx)
	for _, ch := range []<-chan struct{}{station.Ready(), set.Ready()} {
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("the station or the set never became ready")
		}
	}
	return host, set
}

func hasChat(l *launcher.Launcher, sock string) bool {
	return exec.Command(l.Tmux, "-S", sock, "has-session", "-t", "="+sessionhost.ChatSession("work")).Run() == nil
}

func TestAFirstChatStartsOnItsFleetsServerWithTheLeakedGlobalsUnset(t *testing.T) {
	t.Parallel()
	l, home, station := chatRig(t)
	host, set := runSet(t, l, home)
	l.Fleets = host
	work := filepath.Join(home, "tmux", "work.sock")
	if err := set.Ensure(context.Background(), work); err != nil {
		t.Fatal(err)
	}
	// Only the fleet's server holds this one, so only a start that reads that server can unset it.
	if out, err := exec.Command(l.Tmux, "-S", work, "set-environment", "-g", "ADMIRAL_LEAKED", "ship").CombinedOutput(); err != nil {
		t.Fatalf("set-environment: %v: %s", err, out)
	}

	if err := l.StartChat("work"); err != nil {
		t.Fatal(err)
	}

	if !hasChat(l, work) || hasChat(l, station) {
		t.Fatalf("chat on the fleet's server %v, on the station %v; want the fleet's alone", hasChat(l, work), hasChat(l, station))
	}
	out, err := exec.Command(l.Tmux, "-S", work, "show-environment", "-t", "="+sessionhost.ChatSession("work")).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "-ADMIRAL_LEAKED\n") {
		t.Errorf("the chat's session does not unset the server's ADMIRAL_LEAKED (%v):\n%s", err, out)
	}
}

func TestAChatAlreadyOnTheStationIsReusedNotDoubled(t *testing.T) {
	t.Parallel()
	l, home, station := chatRig(t)
	if err := l.StartChat("work"); err != nil {
		t.Fatal(err)
	}
	l.Fleets, _ = runSet(t, l, home)
	work := filepath.Join(home, "tmux", "work.sock")

	if err := l.StartChat("work"); err != nil {
		t.Fatalf("start with a chat already on the station: %v", err)
	}

	if !hasChat(l, station) || hasChat(l, work) {
		t.Errorf("chat on the station %v, on the fleet's server %v; want the station's alone", hasChat(l, station), hasChat(l, work))
	}
}

func TestAChatNameOnTwoMembersRefusesStartAndEveryWrite(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ path, body string }{
		{"start", ""},
		{"messages", `{"text":"hello"}`},
		{"interrupt", ""},
		{"new", ""},
		{"restart", ""},
	} {
		t.Run(c.path, func(t *testing.T) {
			t.Parallel()
			// The station holds the name too, so a fall back to it would act on one of the two.
			svc, own := memberService(t, true, func(own string) []string { return []string{own, own + ".other"} })
			svc.Config = svc.Launcher.Config
			mux := http.NewServeMux()
			svc.Routes(mux)
			w := httptest.NewRecorder()

			mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/chat/work/"+c.path, strings.NewReader(c.body)))

			if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), own+".other") || !strings.Contains(strings.ReplaceAll(w.Body.String(), own+".other", ""), own) {
				t.Errorf("%s = %d %s; want 409 naming both sockets", c.path, w.Code, w.Body)
			}
		})
	}
}
