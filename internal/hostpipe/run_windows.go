package hostpipe

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/permlog"
)

// Run is the admiral host process: it serves the home's pipe until told to shut down. A nonzero ready is a
// handle it writes one byte to once it listens.
func Run(ctx context.Context, version string, ready uintptr) error {
	dir, err := home.Resolve()
	if err != nil {
		return err
	}
	// Panes are told this, and each runs in its own folder.
	if dir, err = filepath.Abs(dir); err != nil {
		return err
	}
	l, err := Listen(dir)
	if err != nil {
		return fmt.Errorf("serve the session host's pipe, which another host may hold: %w", err)
	}
	// A new host numbers its panes from the start again. Only the pipe's winner clears, before anything can launch.
	if err := os.RemoveAll(permlog.OpenDir(dir)); err != nil {
		log.Printf("forget the last host's open prompts: %v", err)
	}
	h := conptyhost.NewConPTY(version)
	h.SetPipe(PipeName(dir))
	h.SetHome(dir)
	if ready != 0 {
		f := os.NewFile(ready, "ready")
		// The starter may have gone; the host serves whether or not it did.
		_, _ = f.Write([]byte{1})
		_ = f.Close()
	}
	return Serve(ctx, l, h, time.After)
}
