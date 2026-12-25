package hostpipe

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/home"
)

// Run is the admiral host process: it serves the home's pipe until told to shut down. A nonzero ready is a
// handle it writes one byte to once it listens.
func Run(ctx context.Context, version string, ready uintptr) error {
	dir, err := home.Resolve()
	if err != nil {
		return err
	}
	l, err := Listen(dir)
	if err != nil {
		return fmt.Errorf("serve the session host's pipe, which another host may hold: %w", err)
	}
	h := conptyhost.NewConPTY(version)
	h.SetPipe(PipeName(dir))
	if ready != 0 {
		f := os.NewFile(ready, "ready")
		// The starter may have gone; the host serves whether or not it did.
		_, _ = f.Write([]byte{1})
		_ = f.Close()
	}
	return Serve(ctx, l, h, time.After)
}
