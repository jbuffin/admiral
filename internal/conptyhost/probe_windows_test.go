// A temporary measurement of what real conhost loses when a pane grows while its program prints.
package conptyhost_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

var probeLine = regexp.MustCompile(`<(\d{6})>`)

func TestProbeLinesAcrossAGrow(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	h := onConPTY(t, ctx)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for run, rows := range []int{24, 24, 40, 40, 40, 40, 40, 60, 60, 60, 60, 60} {
		name := fmt.Sprintf("probe%d", run)
		record := filepath.Join(t.TempDir(), "record")
		pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: name, Argv: []string{self, "-test.run=^TestProbePrinter$"}, Env: systemEnv(map[string]string{paneRole: "printer", "PROBE_RECORD": record, "PROBE_ROWS": strconv.Itoa(rows)}), Anchor: true})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		v, err := h.Join(ctx, pane)
		if err != nil {
			t.Fatalf("Join: %v", err)
		}
		stream := []byte(v.Snapshot().Screen)
		scanned, high, resizedAt := 0, 0, -1
		until := func(done func() bool) {
			for !done() {
				select {
				case b, open := <-v.Output():
					if !open {
						t.Fatalf("run %d: the output closed at line %d", run, high)
					}
					stream = append(stream, b...)
					tail := stream[max(0, scanned-16):]
					for _, m := range probeLine.FindAllSubmatch(tail, -1) {
						n, _ := strconv.Atoi(string(m[1]))
						high = max(high, n)
					}
					scanned = len(stream)
				case <-ctx.Done():
					t.Fatalf("run %d: timed out at line %d after %q", run, high, stream[max(0, len(stream)-2000):])
				}
			}
		}
		if rows != 24 {
			at := 200 + run*37
			until(func() bool { return high >= at })
			resizedAt = len(stream)
			if _, err := h.Resize(ctx, pane, 80, rows); err != nil {
				t.Fatalf("Resize: %v", err)
			}
		}
		until(func() bool { return bytes.Contains(stream, []byte("printing done")) })
		v.Leave()
		body, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		var last, seen int
		if _, err := fmt.Sscan(string(body), &last, &seen); err != nil {
			t.Fatal(err)
		}
		final, err := h.Join(ctx, pane)
		if err != nil {
			t.Fatalf("Join: %v", err)
		}
		s := final.Snapshot()
		final.Leave()
		held := map[int]int{}
		previous, disordered := 0, 0
		for _, m := range probeLine.FindAllStringSubmatch(strings.ReplaceAll(s.Scrollback+"\n"+s.Screen, "\n", " "), -1) {
			n, _ := strconv.Atoi(m[1])
			held[n]++
			if n < previous {
				disordered++
			}
			previous = n
		}
		var missing, twice []int
		for n := 1; n <= last; n++ {
			if held[n] == 0 {
				missing = append(missing, n)
			}
			if held[n] > 1 {
				twice = append(twice, n)
			}
		}
		t.Logf("PROBE run %d to %d rows: resize asked at line %d, printer saw the new height at line %d of %d, missing %d: %v, repeated %d: %v, out of order %d",
			run, rows, 200+run*37, seen, last, len(missing), missing[:min(len(missing), 80)], len(twice), twice[:min(len(twice), 40)], disordered)
		if resizedAt >= 0 && run%5 == 2 {
			from := resizedAt
			if i := bytes.Index(stream[resizedAt:], []byte("\x1b[?25l")); i >= 0 {
				from += i
			} else if i := bytes.Index(stream[resizedAt:], []byte("\x1b[H")); i >= 0 {
				from += i
			}
			t.Logf("PROBE run %d bytes, asked at offset %d, window from %d: %q", run, resizedAt, from, stream[max(0, from-700):min(len(stream), from+2000)])
		}
		if err := h.KillSession(ctx, name); err != nil {
			t.Fatalf("KillSession: %v", err)
		}
	}
}

// TestProbePrinter is that pane's program; it does nothing in an ordinary run. It stops a while after
// it first sees the window at the height asked for, so the resize always lands while it prints.
func TestProbePrinter(t *testing.T) {
	if os.Getenv(paneRole) != "printer" {
		return
	}
	rows, err := strconv.Atoi(os.Getenv("PROBE_ROWS"))
	if err != nil {
		os.Exit(1)
	}
	n, seen, stopAt := 0, 0, 9000
	if rows == 24 {
		stopAt = 3000
	}
	for n < stopAt {
		n++
		fmt.Fprintf(os.Stdout, "<%06d>\r\n", n)
		if rows != 24 && seen == 0 {
			var info windows.ConsoleScreenBufferInfo
			if windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info) == nil && int(info.Window.Bottom-info.Window.Top)+1 == rows {
				seen, stopAt = n, min(n+1500, 9000)
			}
		}
	}
	if err := os.WriteFile(os.Getenv("PROBE_RECORD"), []byte(fmt.Sprintf("%d %d", n, seen)), 0o600); err != nil {
		os.Exit(1)
	}
	fmt.Fprint(os.Stdout, "printing done\r\n")
	select {
	case <-time.After(time.Hour):
	}
}
