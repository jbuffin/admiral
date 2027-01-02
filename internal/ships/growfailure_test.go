package ships

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// halfGrown is a host whose Grow resizes the window and then fails.
type halfGrown struct {
	sessionhost.SessionHost
	restored []sessionhost.SizeMemo
}

var grownMemo = sessionhost.SizeMemo{Before: sessionhost.Size{Cols: 80, Rows: 24}, Grown: true}

func (h *halfGrown) Grow(context.Context, sessionhost.PaneID, int, int) (sessionhost.Size, sessionhost.SizeMemo, error) {
	return sessionhost.Size{}, grownMemo, errors.New("the size could not be read")
}

func (h *halfGrown) RestoreSize(_ context.Context, _ sessionhost.PaneID, memo sessionhost.SizeMemo) (sessionhost.Size, error) {
	h.restored = append(h.restored, memo)
	return memo.Before, nil
}

func TestAWindowGrownByAFailedAnswerIsRestored(t *testing.T) {
	t.Parallel()
	p := newAnswerPane(t, "claude", []conversation.Item{askItem("q", true, "one", "two")})
	host := &halfGrown{SessionHost: p.s.Host}
	p.s.Host = host
	p.needsYou("question")

	code, body := p.post(`{"card":"question","reason":"question","item":"q","answers":[{"options":[2]}]}`)

	if code != http.StatusBadGateway {
		t.Fatalf("code = %d %s, want 502", code, body)
	}
	if len(host.restored) != 1 || host.restored[0] != grownMemo {
		t.Errorf("restored %+v, want the memo of the failed Grow once", host.restored)
	}
}
