//go:build !windows

package shipconv

import (
	"context"
	"net/netip"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/proctree"
)

// paneOwnsPort judges by the listener alone, so the client's address is not used.
func (s *Service) paneOwnsPort(pane string, port int, _ netip.AddrPort) proctree.Owner {
	if pid, ok := s.panePID(pane); ok && listenerBelongsTo(port, pid) {
		return proctree.OwnerPane
	}
	return proctree.OwnerOther
}

const probeWait = 5 * time.Second

// listenerBelongsTo is true when every process listening on the port is the pane's process or one of its
// descendants. A foreign server on a taken port would answer session.resume for a session it does not own,
// so the observer attaches only to its own. Unknown counts as no.
func listenerBelongsTo(port, panePID int) bool {
	if runtime.GOOS == "linux" {
		return listenerBelongsToProc("/proc", port, panePID)
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, "lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-t")
	cmd.Env = childenv.Base()
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		if n, err := strconv.Atoi(f); err == nil {
			pids = append(pids, n)
		}
	}
	return proctree.DescendsFrom(pids, panePID, proctree.Parent(ctx))
}
