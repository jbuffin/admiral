package main

import (
	"errors"
	"slices"
	"testing"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

type stubView struct {
	sessionhost.Servers
	lost       map[string]bool
	unreadable []string
}

func (v stubView) Snapshot() ([]sessionhost.Session, map[string]bool) { return nil, v.lost }
func (v stubView) Unreadable() []string                               { return v.unreadable }

func TestHostStateIsLostWhileAnyMemberIsLostAndNotOnceItIsGone(t *testing.T) {
	t.Parallel()
	one := stubView{lost: map[string]bool{"/h/tmux/a.sock": true}, unreadable: []string{"u1", "u2"}}
	lost, names := hostState(one)
	if !lost {
		t.Error("a lost member does not show as lost")
	}
	if !slices.Equal(names, []string{"u1", "u2"}) {
		t.Errorf("unreadable = %v, want the merged list [u1 u2]", names)
	}
	// A gone member leaves the snapshot's lost map, so no host is lost.
	if lost, _ := hostState(stubView{lost: map[string]bool{}}); lost {
		t.Error("with no member lost the cards still say the host is lost")
	}
}

func TestWallClockEnderAsksTheResolverForTheShipsServer(t *testing.T) {
	t.Parallel()
	boom := errors.New("no such ship")
	var asked []string
	res := func(ship string) (string, sessionhost.Server, *sessionhost.Host, error) {
		asked = append(asked, ship)
		return "", sessionhost.Server{}, nil, boom
	}

	err := wallClockEnderVia(res)("alpha", 30)

	if !errors.Is(err, boom) {
		t.Errorf("ender = %v, want the resolver's error", err)
	}
	if !slices.Equal(asked, []string{"alpha"}) {
		t.Errorf("the resolver was asked for %v, want [alpha]", asked)
	}
}
