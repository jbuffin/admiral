// What reaches a pane's program, and how ending it on purpose reads afterwards.
package conptyhost_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/conformance"
	"github.com/jbuffin/admiral/internal/sessionhost/pipeproto"
)

// TestRecordInput is not a test: it is the program of a pane, which saves so many bytes of its input and exits.
func TestRecordInput(t *testing.T) {
	path := os.Getenv("RECORD_INPUT")
	if path == "" {
		return
	}
	n, err := strconv.Atoi(os.Getenv("RECORD_BYTES"))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, n)
	if _, err := io.ReadFull(os.Stdin, got); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, got, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInputReachesThePanesProgramByteForByte(t *testing.T) {
	ctx := within(t)
	h := running(t, ctx, client(t, newServing(t).dial))
	events, cancel := h.Subscribe()
	defer cancel()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "input")
	want := "\x1b[200~a\rb\x1b[201~" + "\x1b[200~c\x1b[201~\r" + "d\ne" + "\r\x1b\x00\xff"
	pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{self, "-test.run=^TestRecordInput$"},
		Env: map[string]string{"RECORD_INPUT": record, "RECORD_BYTES": strconv.Itoa(len(want))}, Anchor: true})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	for _, send := range []func() error{
		func() error { return h.Paste(ctx, pane, "a\nb", false) },
		func() error { return h.PasteMessage(ctx, pane, "c") },
		func() error { return h.SendText(ctx, pane, "d\ne") },
		func() error { return h.SendKey(ctx, pane, sessionhost.KeyEnter) },
		func() error { return h.SendKey(ctx, pane, sessionhost.KeyEscape) },
		func() error { return h.SendBytes(ctx, pane, []byte{0, 0xff}) },
	} {
		if err := send(); err != nil {
			t.Fatalf("sending input: %v", err)
		}
	}
	await(t, ctx, events, "death of the pane", func(e sessionhost.Event) bool { return e.Kind == sessionhost.PaneDied })
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("the program read %q, want %q", got, want)
	}
}

func TestEndingAHarnessNotesWhyBeforeItsDeathAndKeepsThePane(t *testing.T) {
	bot := conformance.PaneBot(t)
	ctx := within(t)
	h := running(t, ctx, client(t, newServing(t).dial))
	if _, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "ship", Dir: t.TempDir(), Argv: []string{bot, filepath.Join(t.TempDir(), "gate")}}); err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if err := h.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	events, cancel := h.Subscribe()
	defer cancel()
	if err := h.EndHarness(ctx, "ship", "docked", time.Second); err != nil {
		t.Fatalf("EndHarness: %v", err)
	}
	noted := false
	await(t, ctx, events, "death of the pane", func(e sessionhost.Event) bool {
		noted = noted || e.Kind == sessionhost.OptionChanged && e.Option == sessionhost.OptStoppedBy && e.Value == "docked"
		return e.Kind == sessionhost.PaneDied
	})
	if !noted {
		t.Error("the pane died before the event that says why")
	}
	if got, ok := row(h, "ship"); !ok || !got.PaneDead {
		t.Errorf("after EndHarness the unanchored session is there: %v, dead: %v; want both", ok, got.PaneDead)
	}
	if err := h.EndHarness(ctx, "ship", "docked", time.Second); !errors.Is(err, sessionhost.ErrPaneDead) {
		t.Errorf("EndHarness of an ended harness = %v, want ErrPaneDead", err)
	}
}

func TestAPeerThatAsksAndNeverReadsIsHungUpOn(t *testing.T) {
	c := serve(t)
	exchange(t, c, `{"op":"hello","protocol":1,"version":"v"}`)
	exchange(t, c, `{"id":1,"op":"subscribe"}`)
	// The host's writer is now stuck on the snapshot, so these only queue.
	for id := 2; id < 5000; id++ {
		if err := pipeproto.WriteFrame(c, pipeproto.KindJSON, fmt.Appendf(nil, `{"id":%d,"op":"sync"}`, id)); err != nil {
			return
		}
	}
	t.Error("the host still takes calls from a peer that reads none of its answers")
}
