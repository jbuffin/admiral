package chat

import (
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// memberView is a view that says the chat session sits on the named sockets, whatever the station's socket is.
type memberView struct {
	sessionhost.Servers
	socks []string
}

func (v memberView) SocketsOf(string) []string { return v.socks }
func (v memberView) Sessions() []sessionhost.Session {
	var rows []sessionhost.Session
	for _, s := range v.socks {
		rows = append(rows, sessionhost.Session{Name: sessionhost.ChatSession("work"), Socket: s})
	}
	return rows
}

// The rig's server stands for a member: the service's own station socket holds nothing.
func memberService(t *testing.T, onStation bool, socks func(own string) []string) (*Service, string) {
	t.Helper()
	l, home, sock := chatRig(t)
	if err := l.StartChat("work"); err != nil {
		t.Fatal(err)
	}
	svc := serviceFor(t, l, home)
	if !onStation {
		svc.Socket = sock + ".station"
	}
	svc.Servers = memberView{Servers: sessionhost.StationOnly(sessionhost.New(l.Tmux, svc.Socket)), socks: socks(sock)}
	return svc, sock
}

func TestAChatOnAMembersServerHasItsTokenAndPromptKeyFromThatServer(t *testing.T) {
	t.Parallel()
	svc, _ := memberService(t, false, func(own string) []string { return []string{own} })

	if got := svc.ActorToken("work"); got == "" {
		t.Error("the token of a chat on a member's server reads empty: it was read from the station's socket")
	}
	if got := svc.PromptKey("work"); got == "" {
		t.Error("the prompt key of a chat on a member's server reads empty: it was read from the station's socket")
	}
}

func TestAChatNameOnTwoMembersGivesNoTokenAndNoPromptKey(t *testing.T) {
	t.Parallel()
	// The station holds the name too, so a read from it alone would find a token.
	svc, _ := memberService(t, true, func(own string) []string { return []string{own, own + ".other"} })

	if got := svc.ActorToken("work"); got != "" {
		t.Errorf("a name on two servers has token %q: it may be the other server's chat, so refuse", got)
	}
	if key, ok := svc.promptKey("work"); key != "" || ok {
		t.Errorf("a name on two servers has prompt key %q, %v; want none", key, ok)
	}
}

// A pane id means something only on the server that made it, so the chat's row must come from the server it is written to.
func TestTheChatsSessionRowIsFromTheServerItIsWrittenTo(t *testing.T) {
	t.Parallel()
	station := sessionhost.New("tmux", "/h/tmux.sock")
	row := func(socks ...string) (sessionhost.Session, bool) {
		svc := &Service{Socket: station.Socket(), Servers: memberView{Servers: sessionhost.StationOnly(station), socks: socks}}
		return (&fleetChat{Service: svc, key: "work"}).session()
	}

	if got, ok := row("/h/tmux/a.sock", "/h/tmux/b.sock"); ok {
		t.Errorf("the name on two members gave the row on %s, but writes go to the station", got.Socket)
	}
	if got, ok := row("/h/tmux/a.sock", "/h/tmux.sock"); !ok || got.Socket != "/h/tmux.sock" {
		t.Errorf("the name on a member and the station = %q, %v; want the station's row", got.Socket, ok)
	}
	if got, ok := row("/h/tmux/a.sock"); !ok || got.Socket != "/h/tmux/a.sock" {
		t.Errorf("the name on one member = %q, %v; want that member's row", got.Socket, ok)
	}
}
