// What real conhost and the host keep when a pane grows while its program prints.
package conptyhost_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

var printedLine = regexp.MustCompile(`<(\d{6})>`)

func TestAPaneGrownWhileItsProgramPrintsKeepsEveryLineConhostPrinted(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	h := onConPTY(t, ctx)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for run := range 10 {
		name := fmt.Sprintf("grow%d", run)
		rows := 40 + run%2*20
		pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: name, Argv: []string{self, "-test.run=^TestPrinterThatSeesItsWindowGrow$"}, Env: systemEnv(map[string]string{paneRole: "printer", "PRINTER_ROWS": strconv.Itoa(rows)}), Anchor: true})
		if err != nil {
			t.Fatalf("StartSession: %v", err)
		}
		v, err := h.Join(ctx, pane)
		if err != nil {
			t.Fatalf("Join: %v", err)
		}
		stream := v.Snapshot().Screen
		until := func(want string) {
			for !strings.Contains(stream, want) {
				select {
				case b, open := <-v.Output():
					if !open {
						t.Fatalf("run %d: the output closed before %q", run, want)
					}
					// Only the end can newly hold it.
					stream = stream[max(0, len(stream)-len(want)):] + string(b)
				case <-ctx.Done():
					t.Fatalf("run %d: timed out before %q", run, want)
				}
			}
		}
		until(fmt.Sprintf("<%06d>", 200+run*37))
		if _, err := h.Resize(ctx, pane, 80, rows); err != nil {
			t.Fatalf("Resize: %v", err)
		}
		until("printing done")
		v.Leave()
		final, err := h.Join(ctx, pane)
		if err != nil {
			t.Fatalf("Join: %v", err)
		}
		s := final.Snapshot()
		final.Leave()
		var held []int
		for _, m := range printedLine.FindAllStringSubmatch(s.Scrollback+"\n"+s.Screen, -1) {
			n, _ := strconv.Atoi(m[1])
			held = append(held, n)
		}
		if len(held) == 0 {
			t.Fatalf("run %d: the pane holds no numbered line", run)
		}
		// Fewer lines are printed than a snapshot sends, so it holds them from the first.
		want := make([]int, held[len(held)-1])
		for i := range want {
			want[i] = i + 1
		}
		if !slices.Equal(held, want) {
			t.Errorf("run %d to %d rows: of lines 1 to %d the pane holds %d from %d, missing %v", run, rows, held[len(held)-1], len(held), held[0], gaps(held))
		}
		if err := h.KillSession(ctx, name); err != nil {
			t.Fatalf("KillSession: %v", err)
		}
	}
}

func gaps(held []int) []int {
	var out []int
	for i := 1; i < len(held); i++ {
		for n := held[i-1] + 1; n < held[i] && len(out) < 40; n++ {
			out = append(out, n)
		}
	}
	return out
}

// TestPrinterThatSeesItsWindowGrow is that pane's program; it does nothing in an ordinary run. It
// prints on until a while after it sees the height asked for, so the resize lands while it prints.
func TestPrinterThatSeesItsWindowGrow(t *testing.T) {
	if os.Getenv(paneRole) != "printer" {
		return
	}
	rows, err := strconv.Atoi(os.Getenv("PRINTER_ROWS"))
	if err != nil {
		os.Exit(1)
	}
	stopAt, seen := 1800, false
	for n := 1; n <= stopAt; n++ {
		fmt.Fprintf(os.Stdout, "<%06d>\r\n", n)
		var info windows.ConsoleScreenBufferInfo
		if !seen && windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info) == nil && int(info.Window.Bottom-info.Window.Top)+1 == rows {
			seen, stopAt = true, min(n+300, 1800)
		}
	}
	fmt.Fprint(os.Stdout, "printing done\r\n")
	// Held open until the session is killed.
	_, _ = io.Copy(io.Discard, os.Stdin)
}
