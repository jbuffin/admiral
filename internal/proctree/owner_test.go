package proctree_test

// Whose accepted connection it is: the Windows rule over a made-up TCP table and process tree.

import (
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/proctree"
)

func TestTheAcceptingProcessDecidesWhoseConnectionItIs(t *testing.T) {
	const (
		port   = 8080
		pane   = 100
		shell  = 200 // a child of the pane
		server = 300 // a child of the shell
		other  = 900 // not under the pane: its chain ends at the system's first process
		init4  = 4
	)
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ap := netip.MustParseAddrPort
	listen, dialed := ap("127.0.0.1:8080"), ap("127.0.0.1:50000")
	accepted := func(pid int) []proctree.TCPRow { return []proctree.TCPRow{{Local: listen, Remote: dialed, PID: pid}} }
	tree := map[int]int{pane: init4, shell: pane, server: shell, other: init4, init4: 0}
	born := map[int]time.Time{init4: t0, pane: t0.Add(time.Second), shell: t0.Add(2 * time.Second),
		server: t0.Add(3 * time.Second), other: t0.Add(4 * time.Second)}
	paneProcess := proctree.PaneProcess{PID: pane, Created: born[pane]}
	notOwned := []proctree.Owner{proctree.OwnerOther, proctree.OwnerUnknown}
	owned, unknown := []proctree.Owner{proctree.OwnerPane}, []proctree.Owner{proctree.OwnerUnknown}
	foreign := []proctree.Owner{proctree.OwnerOther} // a whole chain that never meets the pane

	for name, c := range map[string]struct {
		rows   []proctree.TCPRow
		pane   proctree.PaneProcess
		tree   map[int]int // nil: tree above
		born   map[int]time.Time
		hidden int // a process that can't be opened
		want   []proctree.Owner
	}{
		"the pane's own process": {rows: accepted(pane), pane: paneProcess, want: owned},
		"a grandchild":           {rows: accepted(server), pane: paneProcess, want: owned},
		"a dual-stack server's IPv4-mapped row": {rows: []proctree.TCPRow{{
			Local: ap("[::ffff:127.0.0.1]:8080"), Remote: ap("[::ffff:127.0.0.1]:50000"), PID: server}}, pane: paneProcess, want: owned},
		// The pane listens and dials, but a stranger took the connection.
		"the listener and the client's end are the pane's": {rows: append([]proctree.TCPRow{
			{Local: listen, Remote: ap("0.0.0.0:0"), PID: pane},
			{Local: dialed, Remote: listen, PID: pane},
		}, accepted(other)...), pane: paneProcess, want: foreign},
		"an unrelated process":            {rows: accepted(other), pane: paneProcess, want: foreign},
		"the pane's PID, another process": {rows: accepted(pane), pane: proctree.PaneProcess{PID: pane, Created: t0.Add(time.Hour)}, want: notOwned},
		"no row":                          {pane: paneProcess, want: unknown},
		"only another client's row": {rows: []proctree.TCPRow{{Local: listen, Remote: ap("127.0.0.1:50001"), PID: server}},
			pane: paneProcess, want: unknown},
		"only another port's row": {rows: []proctree.TCPRow{{Local: ap("127.0.0.1:8081"), Remote: dialed, PID: server}},
			pane: paneProcess, want: unknown},
		"PID 0":                                 {rows: accepted(0), pane: paneProcess, want: unknown},
		"the pane's creation time is not known": {rows: accepted(pane), pane: proctree.PaneProcess{PID: pane}, want: unknown},
		"the pane is not known":                 {rows: accepted(server), want: unknown},
		"the owner can't be opened":             {rows: accepted(server), pane: paneProcess, hidden: server, want: unknown},
		"a process between can't be opened":     {rows: accepted(server), pane: paneProcess, hidden: shell, want: unknown},
		"a broken chain": {rows: accepted(server), pane: paneProcess,
			tree: map[int]int{server: shell}, want: unknown},
		// The shell's PID was reused after the server started, so it is not its parent.
		"a parent younger than its child": {rows: accepted(server), pane: paneProcess,
			born: map[int]time.Time{pane: born[pane], shell: t0.Add(time.Hour), server: born[server]}, want: unknown},
	} {
		t.Run(name, func(t *testing.T) {
			parents, times := tree, born
			if c.tree != nil {
				parents = c.tree
			}
			if c.born != nil {
				times = c.born
			}
			got := proctree.AcceptedOwner(c.rows, port, dialed, c.pane,
				func(pid int) (int, bool) { n, ok := parents[pid]; return n, ok },
				func(pid int) (time.Time, bool) {
					at, ok := times[pid]
					return at, ok && pid != c.hidden
				})
			if !slices.Contains(c.want, got) {
				t.Errorf("owner = %d, want one of %v (pane %d, other %d, unknown %d)",
					got, c.want, proctree.OwnerPane, proctree.OwnerOther, proctree.OwnerUnknown)
			}
		})
	}
}
