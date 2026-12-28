package proctree

import (
	"net/netip"
	"testing"
)

func TestTheCallerIsTheProcessAtTheClientsEndOfTheConnection(t *testing.T) {
	at := netip.MustParseAddrPort
	client, server := at("127.0.0.1:50000"), at("127.0.0.1:7420")
	theirs := TCPRow{Local: client, Remote: server, PID: 10}
	ours := TCPRow{Local: server, Remote: client, PID: 20}
	mapped := TCPRow{Local: at("[::ffff:127.0.0.1]:50000"), Remote: at("[::ffff:127.0.0.1]:7420"), PID: 30}
	other := TCPRow{Local: client, Remote: at("127.0.0.1:80"), PID: 40}
	for _, c := range []struct {
		name string
		rows []TCPRow
		want int
	}{
		{"the client's row, not the server's", []TCPRow{ours, other, theirs}, 10},
		{"a row in the IPv6 table", []TCPRow{ours, mapped}, 30},
		{"two rows for it", []TCPRow{theirs, mapped}, 0},
		{"no row for it", []TCPRow{ours, other}, 0},
		{"a row naming no process", []TCPRow{{Local: client, Remote: server}}, 0},
	} {
		row, ok := clientProcess(c.rows, client, server)
		if ok != (c.want != 0) || ok && row.PID != c.want {
			t.Errorf("%s: %d, %v, want %d", c.name, row.PID, ok, c.want)
		}
	}
}

func TestOnlyAnUnsandboxedProgramOfThisUserIsItsOwn(t *testing.T) {
	const self = "S-1-5-21-1-2-3-1001"
	own := processToken{User: self, Integrity: mediumIntegrity}
	elevated, otherUser, restricted, contained, low := own, own, own, own, own
	elevated.Integrity = 0x3000
	otherUser.User = "S-1-5-21-1-2-3-1002"
	restricted.Restricted = true
	contained.AppContainer = true
	low.Integrity = 0x1000
	for _, c := range []struct {
		name  string
		token processToken
		want  bool
	}{
		{"as the user", own, true},
		{"elevated", elevated, true},
		{"another user", otherUser, false},
		{"restricted", restricted, false},
		{"in an AppContainer", contained, false},
		{"low integrity", low, false},
	} {
		if got := ownProgram(c.token, self); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
