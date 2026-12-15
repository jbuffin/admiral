package ships

import (
	"context"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/riskaccept"
)

// ReplayHeld launches each launch held for the key through Launch and closes the item once nothing replayable is held.
func (s *Service) ReplayHeld(ctx context.Context, fleet, harness, platform string) []riskaccept.HeldResult {
	return nil
}

func marshalHeld(req launcher.Request) ([]byte, error) { return nil, nil }

func unmarshalHeld(raw []byte) (launcher.Request, error) { return launcher.Request{}, nil }
