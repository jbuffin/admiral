// What a ConPTY host does with a pane's environment, program, creation time and Ctrl+C.
package conptyhost_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/testexe"
)

// paneRole makes this test binary a pane's program or a host, in a process of its own.
const paneRole = "ADMIRAL_CONPTY_HOST_ROLE"

// onConPTY is a client of a new ConPTY host, its watcher running.
func onConPTY(t *testing.T, ctx context.Context) sessionhost.SessionHost {
	t.Helper()
	return running(t, ctx, client(t, newServingOf(t, conptyhost.NewConPTY).dial))
}

// exited returns the pane's exit status once it has one.
func exited(t *testing.T, ctx context.Context, h sessionhost.SessionHost, events <-chan sessionhost.Event, name string) int {
	t.Helper()
	var status int
	await(t, ctx, events, "death of "+name, func(e sessionhost.Event) bool {
		s, ok := row(h, name)
		status = s.ExitStatus
		return ok && s.PaneDead
	})
	return status
}

// systemEnv is what a Windows program needs to start at all.
func systemEnv(env map[string]string) map[string]string {
	env["SystemRoot"] = os.Getenv("SystemRoot")
	return env
}

func TestABareProgramNameIsLookedUpOnThePanesPath(t *testing.T) {
	ctx := within(t)
	h := onConPTY(t, ctx)
	bin := filepath.Dir(testexe.Build(t, "github.com/jbuffin/admiral/internal/sessionhost/conformance/internal/panebot"))
	// Nothing is found on the host's own path.
	t.Setenv("PATH", "")
	// The pane's path is spelled as Windows spells it.
	_, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "bare", Argv: []string{"panebot"}, Env: systemEnv(map[string]string{"Path": bin, "PathExt": ".EXE"})})
	if err != nil {
		t.Fatalf("StartSession of a program on the pane's path: %v", err)
	}
}

func TestABatchFileIsRefusedByAClearError(t *testing.T) {
	ctx := within(t)
	h := onConPTY(t, ctx)
	dir := t.TempDir()
	script := filepath.Join(dir, "tool.cmd")
	if err := os.WriteFile(script, []byte("@exit /b 0\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, argv := range map[string]string{"by path": script, "by name": "tool"} {
		_, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: strings.ReplaceAll(name, " ", "-"), Argv: []string{argv}, Env: systemEnv(map[string]string{"Path": dir, "PATHEXT": ".CMD"})})
		if err == nil || !strings.Contains(err.Error(), "batch file") {
			t.Errorf("a batch file %s: %v, want an error that names it a batch file", name, err)
		}
	}
}

// paneClock is the creation time the host gives for the process ReadPanePID names.
type paneClock interface {
	ReadPaneStarted(context.Context, sessionhost.PaneID) (time.Time, error)
}

func TestAPaneReadsTheExactCreationTimeOfItsProcess(t *testing.T) {
	ctx := within(t)
	h := onConPTY(t, ctx)
	bot := testexe.Build(t, "github.com/jbuffin/admiral/internal/sessionhost/conformance/internal/panebot")
	dir := t.TempDir()
	pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "clock", Argv: []string{bot, filepath.Join(dir, "gate")}, Env: systemEnv(map[string]string{}), Anchor: true})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	pid, err := h.ReadPanePID(ctx, pane)
	if err != nil {
		t.Fatalf("ReadPanePID: %v", err)
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(process)
	var created, ended, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &ended, &kernel, &user); err != nil {
		t.Fatal(err)
	}
	clock, ok := h.(paneClock)
	if !ok {
		t.Fatal("the pipe client has no ReadPaneStarted")
	}
	want := time.Unix(0, created.Nanoseconds())
	if got, err := clock.ReadPaneStarted(ctx, pane); err != nil || !got.Equal(want) {
		t.Errorf("ReadPaneStarted = %v, %v, want %v", got, err, want)
	}
}

func TestCtrlCReachesAPaneOfAHostStartedInItsOwnProcessGroup(t *testing.T) {
	ctx := within(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestHostInItsOwnGroup$", "-test.v")
	cmd.Env = append(os.Environ(), paneRole+"=host")
	// As the host is started: with these flags Ctrl+C is off in it until it says otherwise.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
	if out, err := cmd.CombinedOutput(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		t.Errorf("the host in its own process group: %v\n%s", err, out)
	}
}

// TestHostInItsOwnGroup is that host; it does nothing in an ordinary run.
func TestHostInItsOwnGroup(t *testing.T) {
	if os.Getenv(paneRole) != "host" {
		return
	}
	ctx := within(t)
	h := onConPTY(t, ctx)
	events, unsubscribe := h.Subscribe()
	t.Cleanup(unsubscribe)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "interrupted", Argv: []string{self, "-test.run=^TestPaneAwaitingCtrlC$"}, Env: systemEnv(map[string]string{paneRole: "pane"}), Anchor: true})
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	v, err := h.Join(ctx, pane)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	t.Cleanup(v.Leave)
	for seen := v.Snapshot().Screen; !strings.Contains(seen, "waiting for ctrl-c"); {
		select {
		case b, open := <-v.Output():
			if !open {
				t.Fatalf("the output closed after %q", seen)
			}
			seen += string(b)
		case <-ctx.Done():
			t.Fatalf("the pane program never said it was waiting: %q", seen)
		}
	}
	if err := h.SendBytes(ctx, pane, []byte{3}); err != nil {
		t.Fatalf("SendBytes: %v", err)
	}
	if status := exited(t, ctx, h, events, "interrupted"); status != 7 {
		t.Errorf("the pane exited %d, want 7, which it exits with on an interrupt", status)
	}
}

// TestPaneAwaitingCtrlC is that pane's program; it does nothing in an ordinary run.
func TestPaneAwaitingCtrlC(t *testing.T) {
	if os.Getenv(paneRole) != "pane" {
		return
	}
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	_, _ = os.Stdout.WriteString("waiting for ctrl-c\r\n")
	<-interrupted
	os.Exit(7)
}
