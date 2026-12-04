package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

// fleetModule is a Module with something to send a station that opens a fleet.
type fleetModule interface {
	FleetOpened(c *Client, fleet string)
}

// FleetOpen serves a station socket's fleet_open.
func (s *Server) FleetOpen(_ context.Context, c *Client, raw json.RawMessage) {
	// A browser already gets every push of this station's fleets.
	fleet, ok := stationFleet(c, raw)
	if !ok || s.Config == nil {
		return
	}
	if _, known := s.Config.Current().Fleet(fleet); !known {
		return
	}
	c.openFleet(fleet)
	for _, m := range s.Modules {
		if m, ok := m.(fleetModule); ok {
			m.FleetOpened(c, fleet)
		}
	}
	_ = c.send(map[string]string{"type": "fleet_opened", "fleet": fleet})
}

// FleetClose serves a station socket's fleet_close.
func (s *Server) FleetClose(_ context.Context, c *Client, raw json.RawMessage) {
	if fleet, ok := stationFleet(c, raw); ok {
		c.closeFleet(fleet)
	}
}

func stationFleet(c *Client, raw json.RawMessage) (string, bool) {
	var m struct {
		Fleet string `json:"fleet"`
	}
	if c.station == "" || json.Unmarshal(raw, &m) != nil || m.Fleet == "" {
		return "", false
	}
	return m.Fleet, true
}

// OpenFleets are the fleets a station's socket has open, oldest first. It takes no lock, so a SendOnce build may call it.
func (c *Client) OpenFleets() []string {
	if p := c.fleets.Load(); p != nil {
		return *p
	}
	return nil
}

func (c *Client) openFleet(fleet string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Forgotten on a repeat too, so the snapshot is sent again.
	c.forgetFleet(fleet)
	fleets := slices.Clone(c.OpenFleets())
	if !slices.Contains(fleets, fleet) {
		fleets = append(fleets, fleet)
		if len(fleets) > MaxOpenConversations {
			c.forgetFleet(fleets[0])
			fleets = fleets[1:]
		}
	}
	c.fleets.Store(&fleets)
}

func (c *Client) closeFleet(fleet string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forgetFleet(fleet)
	fleets := slices.DeleteFunc(slices.Clone(c.OpenFleets()), func(f string) bool { return f == fleet })
	c.fleets.Store(&fleets)
}

// forgetFleet drops what SendOnce remembers of a fleet's pushes; mu is held.
func (c *Client) forgetFleet(fleet string) {
	delete(c.sent, "chat:"+fleet)
	delete(c.sent, "sources")
}

// takes reports whether SendOnce may deliver key. A station's socket is dropped by default,
// so a new module's message never reaches a station unasked.
func (c *Client) takes(key string) bool {
	if c.station == "" || slices.Contains(stationKeys, key) {
		return true
	}
	fleets := c.OpenFleets()
	if key == "sources" {
		return len(fleets) > 0
	}
	fleet, chat := strings.CutPrefix(key, "chat:")
	return chat && slices.Contains(fleets, fleet)
}

// FleetHeld reports whether any station's socket has fleet open.
func (h *Hub) FleetHeld(fleet string) bool {
	return slices.ContainsFunc(h.snapshot(), func(c *Client) bool { return slices.Contains(c.OpenFleets(), fleet) })
}
