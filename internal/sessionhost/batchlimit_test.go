package sessionhost

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// sized is writes whose tmux commands take size bytes in all: each argument and its terminator.
func sized(pane PaneID, size int) []Option {
	names := []string{"one", "two", "three"}
	var opts []Option
	for i, name := range names {
		share := size / len(names)
		if i == 0 {
			share += size % len(names)
		}
		overhead := 0
		for _, arg := range []string{"set-option", "-p", "-t", string(pane), "@admiral-" + name, ""} {
			overhead += len(arg) + 1
		}
		opts = append(opts, Option{Name: name, Value: strings.Repeat("x", share-overhead)})
	}
	return opts
}

// 15000 is what one tmux client message holds; only the real tmux shows that it does.
func TestSetPaneBatchesTakesAWholeTmuxMessageAndNoMore(t *testing.T) {
	t.Parallel()
	tmux := needTmux(t)
	_, sock := tmuxRig(t, tmux)
	ops, ctx := OpenAt(tmux, sock), context.Background()
	under, over := newPane(t, tmux, sock, "under"), newPane(t, tmux, sock, "over")

	opts := sized(under, 15000)
	if err := ops.SetPaneBatches(ctx, []PaneBatch{{Pane: under, Options: opts}}); err != nil {
		t.Fatalf("SetPaneBatches of 15000 bytes: %v", err)
	}
	for _, opt := range opts {
		if got := tmuxRun(t, tmux, sock, "show-options", "-pqv", "-t", string(under), "@admiral-"+opt.Name); got != opt.Value {
			t.Errorf("%s holds %d bytes, want %d", opt.Name, len(got), len(opt.Value))
		}
	}

	err := ops.SetPaneBatches(ctx, []PaneBatch{{Pane: over, Options: sized(over, 15001)}})
	var limit *LimitError
	if !errors.As(err, &limit) {
		t.Fatalf("SetPaneBatches of 15001 bytes = %v, want a *LimitError", err)
	}
	for _, name := range []string{"one", "two", "three"} {
		if got := tmuxRun(t, tmux, sock, "show-options", "-pqv", "-t", string(over), "@admiral-"+name); got != "" {
			t.Errorf("a refused batch wrote %s", name)
		}
	}
}
