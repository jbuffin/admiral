// Ending a pane on a real pseudoconsole: a program that ignores the close leaves nothing behind.
package conptyhost_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// reportTo is where the pane's program and its child say which processes they are.
const reportTo = "ADMIRAL_CONPTY_HOST_REPORT"

type report struct {
	Role string
	PID  int
}

// TestPaneThatIgnoresTheClose is a pane's program and its child; it does nothing in an ordinary run.
func TestPaneThatIgnoresTheClose(t *testing.T) {
	role := os.Getenv(paneRole)
	if role != "stubborn" && role != "lingerer" {
		return
	}
	if role == "stubborn" {
		// Go turns the console's close event into SIGTERM, and holds the event's handler while notified.
		signal.Notify(make(chan os.Signal, 1), syscall.SIGTERM)
		// Detached, it has no console to be told of the close: only the job can end it.
		child := exec.Command(os.Args[0], "-test.run=^TestPaneThatIgnoresTheClose$")
		child.Env = append(os.Environ(), paneRole+"=lingerer")
		child.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
	}
	conn, err := net.Dial("tcp", os.Getenv(reportTo))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(conn).Encode(report{role, os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	// Until the test hangs up, so a survivor of a failed test does not stay for good.
	_, _ = io.Copy(io.Discard, conn)
}

// processes waits for both to report, and opens each while it still runs.
func processes(t *testing.T, ctx context.Context, ln *net.TCPListener) map[string]windows.Handle {
	t.Helper()
	until, _ := ctx.Deadline()
	if err := ln.SetDeadline(until); err != nil {
		t.Fatal(err)
	}
	open := map[string]windows.Handle{}
	for len(open) < 2 {
		conn, err := ln.Accept()
		if err != nil {
			t.Fatalf("only %d of the pane's two processes reported: %v", len(open), err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetDeadline(until)
		var r report
		if err := json.NewDecoder(conn).Decode(&r); err != nil {
			t.Fatal(err)
		}
		process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(r.PID))
		if err != nil {
			t.Fatalf("open the %s process: %v", r.Role, err)
		}
		t.Cleanup(func() {
			_ = windows.TerminateProcess(process, 1)
			_ = windows.CloseHandle(process)
		})
		open[r.Role] = process
	}
	return open
}

func TestNeitherAProgramThatIgnoresTheCloseNorItsChildOutlivesAPaneTheHostEnds(t *testing.T) {
	for name, c := range map[string]struct {
		end func(context.Context, sessionhost.SessionHost, sessionhost.PaneID) error
		how string
	}{
		"EndHarness": {how: sessionhost.StoppedHowTerminated, end: func(ctx context.Context, h sessionhost.SessionHost, _ sessionhost.PaneID) error {
			return h.EndHarness(ctx, "stubborn", "stop", 0)
		}},
		"KillPane": {end: func(ctx context.Context, h sessionhost.SessionHost, pane sessionhost.PaneID) error {
			return h.KillPane(ctx, pane)
		}},
		"KillSession": {end: func(ctx context.Context, h sessionhost.SessionHost, _ sessionhost.PaneID) error {
			return h.KillSession(ctx, "stubborn")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := within(t)
			h := onConPTY(t, ctx)
			ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ln.Close() })
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "stubborn", Argv: []string{self, "-test.run=^TestPaneThatIgnoresTheClose$"},
				Env: systemEnv(map[string]string{paneRole: "stubborn", reportTo: ln.Addr().String()}), Anchor: true})
			if err != nil {
				t.Fatalf("StartSession: %v", err)
			}
			running := processes(t, ctx, ln)
			if err := c.end(ctx, h, pane); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			until, _ := ctx.Deadline()
			for role, process := range running {
				// A kill is answered once asked for; the process's own handle says when it has ended.
				if event, err := windows.WaitForSingleObject(process, uint32(max(time.Until(until), 0).Milliseconds())); event != windows.WAIT_OBJECT_0 {
					t.Errorf("the %s process outlived the pane: %d, %v", role, event, err)
				}
			}
			if c.how == "" {
				return
			}
			if got, err := h.ReadOwnOption(ctx, pane, sessionhost.OptStoppedHow); err != nil || got != c.how {
				t.Errorf("the pane's %s = %q, %v, want %q", sessionhost.OptStoppedHow, got, err, c.how)
			}
		})
	}
}
