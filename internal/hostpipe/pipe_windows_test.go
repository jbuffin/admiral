// The host over the real pipe and real processes. This test binary is also the host, the server that starts
// one and the program in a pane, by its first argument.
package hostpipe

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	winio "github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/conptyhost"
	"github.com/jbuffin/admiral/internal/permlog"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "host":
			ready, _ := strconv.ParseUint(os.Args[len(os.Args)-1], 10, strconv.IntSize)
			exitOn(Run(context.Background(), "test", uintptr(ready)))
		case "closing":
			exitOn(closingHost())
		case "starter":
			exitOn(starter())
		case "pane":
			_, err := io.Copy(io.Discard, os.Stdin)
			exitOn(err)
		}
	}
	os.Exit(m.Run())
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// starter is a server: told to on stdin, it starts the home's host, says so and waits to be killed.
func starter() error {
	in := bufio.NewReader(os.Stdin)
	if _, err := in.ReadString('\n'); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := launch(context.Background(), self, os.Getenv("ADMIRAL_HOME")); err != nil {
		return err
	}
	fmt.Println("started")
	_, err = io.Copy(io.Discard, in)
	return err
}

// closingHost is a host that, once it has given up its pipe, does not exit until told to on stdin.
func closingHost() error {
	dir := os.Getenv("ADMIRAL_HOME")
	l, err := Listen(dir)
	if err != nil {
		return err
	}
	h := conptyhost.NewConPTY("test")
	h.SetPipe(PipeName(dir))
	fmt.Println("listening")
	if err := Serve(context.Background(), l, h, time.After); err != nil {
		return err
	}
	fmt.Println("closed")
	_, err = bufio.NewReader(os.Stdin).ReadString('\n')
	return err
}

// waited says when a Wait that means to block has begun.
type waited struct {
	Process
	waiting chan<- struct{}
}

func (p waited) Wait(ctx context.Context) error {
	if ctx.Err() == nil {
		select {
		case p.waiting <- struct{}{}:
		default:
		}
	}
	return p.Process.Wait(ctx)
}

func TestRestartOutlastsAClosingHostAndNoneIsStartedBesideIt(t *testing.T) {
	dir := testHome(t)
	old := exec.Command(self(t), "closing")
	old.Stderr = os.Stderr
	in, err := old.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := old.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = old.Process.Kill()
		_ = old.Wait()
	})
	lines := bufio.NewReader(out)
	said := func(want string) {
		t.Helper()
		if line, err := lines.ReadString('\n'); err != nil || strings.TrimSpace(line) != want {
			t.Fatalf("the old host said %q (%v), want %q", line, err, want)
		}
	}
	said("listening")
	exited, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(old.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(exited)

	waiting := make(chan struct{}, 1)
	system := windowsSystem(dir)
	system.Server = func(conn net.Conn) (Process, error) {
		host, err := serverOf(conn)
		if err != nil {
			return nil, err
		}
		return waited{host, waiting}, nil
	}
	launches := 0
	launchHost := system.Launch
	system.Launch = func(ctx context.Context, exe string) error {
		launches++
		return launchHost(ctx, exe)
	}
	client := New(system, self(t), "test")
	restarted := make(chan error, 1)
	go func() { restarted <- client.Restart(context.Background()) }()
	said("closed")
	select {
	case <-waiting:
	case err := <-restarted:
		t.Fatalf("Restart = %v before the old host had exited", err)
	}

	if conn, err := client.DialOrStart(t.Context()); !errors.Is(err, sessionhost.ErrHostClosing) {
		t.Errorf("DialOrStart = %v, want ErrHostClosing", err)
		if conn != nil {
			_ = conn.Close()
		}
	}
	if launches != 0 {
		t.Errorf("%d hosts started beside one that had not exited", launches)
	}

	if _, err := io.WriteString(in, "go\n"); err != nil {
		t.Fatal(err)
	}
	if err := <-restarted; err != nil {
		t.Fatalf("Restart = %v", err)
	}
	if got, err := windows.WaitForSingleObject(exited, 0); err != nil || got != windows.WAIT_OBJECT_0 {
		t.Errorf("the old host had not exited when Restart returned (%d, %v)", got, err)
	}
	conn, err := client.DialOrStart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if launches != 1 {
		t.Errorf("%d hosts started, want one", launches)
	}
}

// testHome is a home whose host, if the test leaves one, ends with the test.
func testHome(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	// Registered after TempDir so that it runs first: the host sits in the folder.
	t.Cleanup(func() {
		if err := New(windowsSystem(dir), "", "test").Restart(context.Background()); err != nil {
			t.Errorf("end the test's host: %v", err)
		}
	})
	return dir
}

func self(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestASecondHostOnAHomeIsRefused(t *testing.T) {
	dir := t.TempDir()
	first, err := Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Listen(dir); err == nil {
		_ = second.Close()
		t.Error("a second listener took the home's pipe")
	}
	_ = first.Close()
}

func TestThePipeIsTheUsersAlone(t *testing.T) {
	dir := t.TempDir()
	l, err := Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		accepted <- c
	}()
	t.Cleanup(func() {
		_ = l.Close()
		if c := <-accepted; c != nil {
			_ = c.Close()
		}
	})
	conn, err := Dial(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	h, err := pipeHandle(conn)
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	if owner, _, err := sd.Owner(); err != nil || !owner.Equals(user) {
		t.Errorf("owner = %v (%v), want %v", owner, err, user)
	}
	if control, _, err := sd.Control(); err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Errorf("the access list is not protected: %#x (%v)", control, err)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		t.Fatalf("access list = %s (%v), want one entry", sd, err)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	if sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)); ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(user) {
		t.Errorf("access list = %s, want only %s allowed", sd, user)
	}
}

func TestDialSaysWhenNoHostServes(t *testing.T) {
	if _, err := Dial(t.Context(), t.TempDir()); !errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("Dial = %v, want ErrNoHost", err)
	}
}

// Another account's pipe cannot be made here, but one that shuts this user out reads the same.
func TestAPipeThisUserMayNotOpenIsNotOurs(t *testing.T) {
	dir := t.TempDir()
	user, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	l, err := winio.ListenPipe(PipeName(dir), &winio.PipeConfig{SecurityDescriptor: "O:" + user.String() + "D:P(A;;FA;;;SY)"})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, err = Dial(t.Context(), dir)
	if !errors.Is(err, sessionhost.ErrNotOurHost) || errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("Dial = %v, want ErrNotOurHost and not ErrNoHost", err)
	}
}

// served is a pipe under the home's name with the given descriptor, and the home.
func served(t *testing.T, sddl func(user string) string) string {
	t.Helper()
	dir := t.TempDir()
	user, err := currentUser()
	if err != nil {
		t.Fatal(err)
	}
	l, err := winio.ListenPipe(PipeName(dir), &winio.PipeConfig{SecurityDescriptor: sddl(user.String())})
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		accepted <- c
	}()
	t.Cleanup(func() {
		_ = l.Close()
		if c := <-accepted; c != nil {
			_ = c.Close()
		}
	})
	return dir
}

// A sandboxed process of this user owns what it makes, and carries a low label.
func TestAPipeALessTrustedProcessMadeIsNotOurs(t *testing.T) {
	dir := served(t, func(user string) string { return "O:" + user + "D:P(A;;FA;;;" + user + ")S:(ML;;NW;;;LW)" })
	conn, err := Dial(t.Context(), dir)
	if !errors.Is(err, sessionhost.ErrNotOurHost) {
		t.Errorf("Dial = %v, want ErrNotOurHost", err)
	}
	if conn != nil {
		_ = conn.Close()
	}
}

func TestAPipeAnotherAccountOwnsIsNotOurs(t *testing.T) {
	dir := served(t, func(user string) string { return "O:" + user + "D:P(A;;FA;;;" + user + ")" })
	conn, err := Dial(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// No account can be made here, so the same pipe is judged against one that does not own it.
	other, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	if err := ours(conn, other); !errors.Is(err, sessionhost.ErrNotOurHost) {
		t.Errorf("ours = %v, want ErrNotOurHost", err)
	}
}

func TestAPipeWhoseServerEndClosedHasNoHost(t *testing.T) {
	dir := t.TempDir()
	l, err := Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		accepted <- c
	}()
	conn, err := Dial(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	server := <-accepted
	if server == nil {
		t.Fatal("no connection was accepted")
	}
	_ = server.Close()
	host, err := serverOf(conn)
	if !errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("serverOf = %v, want ErrNoHost", err)
	}
	if host != nil {
		_ = host.Close()
	}
}

func TestAHostFolderThatTakesFromAboveIsClosed(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(dir+`\host`, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(dir, self(t), "test"); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(dir+`\host`, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if control, _, err := sd.Control(); err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Errorf("access list = %s (%v), want one that takes nothing from above", sd, err)
	}
}

func TestAHostThatHasExitedIsNoHost(t *testing.T) {
	dir := testHome(t)
	conn, err := New(windowsSystem(dir), self(t), "test").DialOrStart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	host, err := serverOf(conn)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err := host.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := host.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if gone, err := serverOf(conn); !errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("serverOf = %v, want ErrNoHost", err)
		if gone != nil {
			_ = gone.Close()
		}
	}
}

func TestANewHostForgetsTheLastOnesOpenPrompts(t *testing.T) {
	dir := testHome(t)
	open := filepath.Join(dir, permlog.Dir, ".open")
	if err := os.MkdirAll(open, 0o700); err != nil {
		t.Fatal(err)
	}
	// The new host numbers its panes from the start again, so this would be taken for its own pane's prompt.
	if err := os.WriteFile(filepath.Join(open, "1"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	conn, err := New(windowsSystem(dir), self(t), "test").DialOrStart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := os.Stat(filepath.Join(open, "1")); !os.IsNotExist(err) {
		t.Errorf("the last host's open prompt is still there (%v)", err)
	}
}

func TestAHomeSpelledRelativeGetsTheHostOfThatFolder(t *testing.T) {
	dir := testHome(t)
	t.Chdir(filepath.Dir(dir))
	t.Setenv("ADMIRAL_HOME", filepath.Base(dir))
	client, err := Open(filepath.Base(dir), "test")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := client.DialOrStart(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// A host started in the home with the relative spelling would serve the pipe of a folder inside it.
	other, err := Dial(t.Context(), dir)
	if err != nil {
		t.Fatalf("dial the home's host: %v", err)
	}
	_ = other.Close()
}

var isProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

func inJob(t *testing.T, process, job windows.Handle) bool {
	t.Helper()
	var in int32
	if ok, _, err := isProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&in))); ok == 0 {
		t.Fatalf("IsProcessInJob: %v", err)
	}
	return in != 0
}

func TestTheHostAndItsPanesOutliveAKilledStarter(t *testing.T) {
	for name, breakaway := range map[string]bool{"breakaway allowed": true, "breakaway refused": false} {
		t.Run(name, func(t *testing.T) {
			dir := testHome(t)
			job, err := windows.CreateJobObject(nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			closeJob := func() {
				if job != 0 {
					_ = windows.CloseHandle(job)
					job = 0
				}
			}
			t.Cleanup(closeJob)
			// A job that kills what it holds, as a service manager's can, is one the host has to leave.
			if breakaway {
				info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
					LimitFlags: windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK | windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE}}
				if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
					uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
					t.Fatal(err)
				}
			}
			server := exec.Command(self(t), "starter")
			server.Stderr = os.Stderr
			in, err := server.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := server.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			killed := false
			kill := func() {
				if !killed {
					killed = true
					_ = server.Process.Kill()
					_ = server.Wait()
				}
			}
			t.Cleanup(kill)
			p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(server.Process.Pid))
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(p)
			if err := windows.AssignProcessToJobObject(job, p); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(in, "go\n"); err != nil {
				t.Fatal(err)
			}
			if line, err := bufio.NewReader(out).ReadString('\n'); err != nil {
				t.Fatalf("the starter did not start a host: %q %v", line, err)
			}

			conn, err := Dial(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			host, err := serverOf(conn)
			_ = conn.Close()
			if err != nil {
				t.Fatal(err)
			}
			defer host.Close()
			if in := inJob(t, host.(serverProcess).handle, job); in == breakaway {
				t.Errorf("the host is in the starter's job: %v", in)
			}
			client, err := sessionhost.NewPipeHost(func(ctx context.Context) (net.Conn, error) { return Dial(ctx, dir) }, "test")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.StartSession(t.Context(), sessionhost.SessionSpec{Name: "ship", Dir: dir, Argv: []string{self(t), "pane"}, Env: map[string]string{"SystemRoot": os.Getenv("SystemRoot")}, Anchor: true}); err != nil {
				t.Fatal(err)
			}

			kill()
			closeJob()
			sessions, err := client.ReadSessions(t.Context())
			if err != nil || len(sessions) != 1 || sessions[0].PaneDead {
				t.Errorf("after the starter was killed: %+v, %v", sessions, err)
			}
		})
	}
}

func TestAnOldCopyGoesOnceNoHostRunsIt(t *testing.T) {
	dir := testHome(t)
	old, err := Prepare(dir, self(t), "old")
	if err != nil {
		t.Fatal(err)
	}
	if err := launch(t.Context(), old, dir); err != nil {
		t.Fatal(err)
	}
	// A second build: the same program with one byte after it.
	data, err := os.ReadFile(self(t))
	if err != nil {
		t.Fatal(err)
	}
	next := t.TempDir() + `\next.exe`
	if err := os.WriteFile(next, append(data, 0), 0o600); err != nil {
		t.Fatal(err)
	}
	copied, err := Prepare(dir, next, "new")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("the copy a host runs is gone: %v", err)
	}
	if err := New(windowsSystem(dir), copied, "new").Retire(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := Dial(t.Context(), dir); !errors.Is(err, sessionhost.ErrNoHost) {
		t.Errorf("Dial after Retire = %v, want no host", err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the old copy is still there (%v)", err)
	}
}
