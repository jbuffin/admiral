// Every tier of the session host conformance suite against a host whose panes are pseudoconsoles.
package conptyhost_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
)

func TestConformanceOnConPTY(t *testing.T) {
	conformance.Run(t, func(t *testing.T) conformance.Subject {
		s := newServingOf(t, conptyhost.NewConPTY)
		return conformance.Subject{
			Host:        client(t, s.dial),
			Crash:       s.crash,
			Missing:     func(live sessionhost.PaneID) sessionhost.PaneID { return live + "999999" },
			DropViewers: func(*testing.T, sessionhost.PaneID) { s.dropJoins() },
		}
	})
}
