package server

import (
	"context"
	"encoding/json"
)

// FleetOpen serves a station socket's fleet_open.
func (s *Server) FleetOpen(context.Context, *Client, json.RawMessage) {}

// FleetClose serves a station socket's fleet_close.
func (s *Server) FleetClose(context.Context, *Client, json.RawMessage) {}
