// A real program on a real pseudoconsole: what it is given, what it prints, and that nothing outlives its pane.
package conpty_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/childproc"
	"github.com/jbuffin/admiral/internal/conpty"
)

const (
	roleVar = "CONPTY_TEST_ROLE"
	addrVar = "CONPTY_TEST_ADDR"
	printed = "printed-by-the-pane"
)

// deadline is the one clock of a test: every wait ends by it.
const deadline = 60 * time.Second

// said is one message from a program to the test, over its own connection.
type said struct {
	Role       string
	PID        int
	Args, Env  []string
	Dir        string
	Cols, Rows int
	Line       string
	Closed     bool
}

// Windows has no sh, so the test binary plays the program in the pane, what that starts, and the host.
func TestMain(m *testing.M) {
	role := os.Getenv(roleVar)
	if role == "" {
		os.Exit(m.Run())
	}
	if err := play(role); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(100)
	}
	os.Exit(0)
}

func play(role string) error {
	if role == "host" {
		p, err := start(os.Getenv(addrVar), "ignores")
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, p)
		select {}
	}
	if role == "floods" {
		for line := strings.Repeat("x", 4096); ; {
			if _, err := fmt.Println(line); err != nil {
				return err
			}
		}
	}
	closed := make(chan os.Signal, 1)
	if role == "ignores" {
		// Go turns the console's close event into SIGTERM, and holds the event's handler while notified.
		signal.Notify(closed, syscall.SIGTERM)
	}
	if role == "ignores" || role == "leaves" {
		// Detached, it has no console to be told of the close: only the job can end it.
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), roleVar+"=lingers")
		child.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
		if err := child.Start(); err != nil {
			return err
		}
	}
	conn, err := net.Dial("tcp", os.Getenv(addrVar))
	if err != nil {
		return err
	}
	tell := json.NewEncoder(conn)
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	hello := said{Role: role, PID: os.Getpid(), Args: os.Args, Env: os.Environ(), Dir: dir}
	hello.Cols, hello.Rows = consoleSize()
	if role != "lingers" {
		fmt.Println(printed)
	}
	if err := tell.Encode(hello); err != nil {
		return err
	}
	switch role {
	case "lingers":
		// Until the test hangs up, so a survivor of a failed test does not stay for good.
		_, _ = io.Copy(io.Discard, conn)
	case "ignores":
		<-closed
		if err := tell.Encode(said{Closed: true}); err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, conn)
	default:
		for in := bufio.NewScanner(os.Stdin); in.Scan(); {
			line := in.Text()
			if status, ok := strings.CutPrefix(line, "exit "); ok {
				n, err := strconv.Atoi(status)
				if err != nil {
					return err
				}
				os.Exit(n)
			}
			m := said{Line: line}
			m.Cols, m.Rows = consoleSize()
			if err := tell.Encode(m); err != nil {
				return err
			}
		}
	}
	return nil
}

// consoleSize is zero where there is no console.
func consoleSize() (cols, rows int) {
	out, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	if err != nil {
		return 0, 0
	}
	var info windows.ConsoleScreenBufferInfo
	if windows.GetConsoleScreenBufferInfo(out, &info) != nil {
		return 0, 0
	}
	return int(info.Window.Right-info.Window.Left) + 1, int(info.Window.Bottom-info.Window.Top) + 1
}

func config(addr, role string) (conpty.Config, error) {
	self, err := os.Executable()
	return conpty.Config{
		Path: self, Args: []string{self}, Dir: os.TempDir(), Cols: 100, Rows: 30,
		Env: []string{"SystemRoot=" + os.Getenv("SystemRoot"), roleVar + "=" + role, addrVar + "=" + addr},
	}, err
}

func start(addr, role string) (*conpty.Pane, error) {
	c, err := config(addr, role)
	if err != nil {
		return nil, err
	}
	return conpty.Start(c)
}

// station is where the programs of one test report.
type station struct {
	t     *testing.T
	ln    *net.TCPListener
	until time.Time
	seen  map[string]*program
}

type program struct {
	t     *testing.T
	conn  net.Conn
	from  *json.Decoder
	hello said
}

func listen(t *testing.T) *station {
	t.Helper()
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	until := time.Now().Add(deadline)
	if err := ln.SetDeadline(until); err != nil {
		t.Fatal(err)
	}
	return &station{t: t, ln: ln, until: until, seen: map[string]*program{}}
}

func (s *station) addr() string { return s.ln.Addr().String() }

// program waits for the program that plays role to report.
func (s *station) program(role string) *program {
	s.t.Helper()
	for s.seen[role] == nil {
		conn, err := s.ln.Accept()
		if err != nil {
			s.t.Fatalf("the %q program did not report: %v", role, err)
		}
		s.t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetDeadline(s.until)
		p := &program{t: s.t, conn: conn, from: json.NewDecoder(conn)}
		p.hello = p.next()
		s.seen[p.hello.Role] = p
	}
	return s.seen[role]
}

func (p *program) next() said {
	p.t.Helper()
	var m said
	if err := p.from.Decode(&m); err != nil {
		p.t.Fatalf("no message from the %q program: %v", p.hello.Role, err)
	}
	return m
}

// gone waits for the program's end, which closes or resets its connection.
func (p *program) gone() {
	p.t.Helper()
	var m said
	err := p.from.Decode(&m)
	var timeout net.Error
	if err == nil || errors.As(err, &timeout) && timeout.Timeout() {
		p.t.Errorf("the %q program (process %d) is still running", p.hello.Role, p.hello.PID)
	}
}

// hold opens the running program, and gives a check that it has ended by now.
func (p *program) hold() (ended func()) {
	p.t.Helper()
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(p.hello.PID))
	if err != nil {
		p.t.Fatalf("open the %q program: %v", p.hello.Role, err)
	}
	p.t.Cleanup(func() { _ = windows.CloseHandle(h) })
	return func() {
		p.t.Helper()
		if event, err := windows.WaitForSingleObject(h, 0); event != windows.WAIT_OBJECT_0 {
			p.t.Errorf("the %q program (process %d) has not ended: %d, %v", p.hello.Role, p.hello.PID, event, err)
		}
	}
}

// pane is a started pane that is ended with the test.
type pane struct {
	*conpty.Pane
	t     *testing.T
	until time.Time
	ended chan struct{}
	// drained is closed once the output has ended; nil until someone drains.
	drained chan struct{}
	// status is set once ended is closed.
	status int
}

func (s *station) start(c conpty.Config) *pane {
	s.t.Helper()
	p, err := conpty.Start(c)
	if err != nil {
		s.t.Fatalf("Start: %v", err)
	}
	started := &pane{Pane: p, t: s.t, until: s.until, ended: make(chan struct{})}
	go func() {
		defer close(started.ended)
		started.status = p.Wait()
	}()
	s.t.Cleanup(func() {
		_ = p.Kill()
		started.wait()
		if started.drained == nil {
			started.drain()
		}
		within(s.t, started.until, "the end of the output", started.drained)
	})
	return started
}

func (s *station) run(role string) *pane {
	s.t.Helper()
	c, err := config(s.addr(), role)
	if err != nil {
		s.t.Fatal(err)
	}
	return s.start(c)
}

func (p *pane) wait() int {
	p.t.Helper()
	within(p.t, p.until, "the return of Wait", p.ended)
	return p.status
}

// drain reads the pane, as its host does, and gives everything it printed once the output ends.
func (p *pane) drain() <-chan string {
	all := make(chan string, 1)
	p.drained = make(chan struct{})
	go func() {
		defer close(p.drained)
		var out bytes.Buffer
		_, _ = io.Copy(&out, p.Pane)
		all <- out.String()
	}()
	return all
}

// drainUntil drains the pane, and closes the channel once it has printed the marks, in their order.
func (p *pane) drainUntil(marks ...string) <-chan struct{} {
	printed := make(chan struct{})
	p.drained = make(chan struct{})
	go func() {
		defer close(p.drained)
		var out []byte
		for chunk := make([]byte, 4096); ; {
			n, err := p.Read(chunk)
			out = append(out, chunk[:n]...)
			for len(marks) > 0 {
				_, after, found := bytes.Cut(out, []byte(marks[0]))
				if !found {
					break
				}
				out, marks = after, marks[1:]
				if len(marks) == 0 {
					close(printed)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return printed
}

// enter types a line at the pane's program.
func (p *pane) enter(line string) {
	p.t.Helper()
	if _, err := p.Write([]byte(line + "\r")); err != nil {
		p.t.Fatalf("Write(%q): %v", line, err)
	}
}

func within[T any](t *testing.T, until time.Time, what string, c <-chan T) T {
	t.Helper()
	// What has happened counts, even once the clock has run out.
	select {
	case v := <-c:
		return v
	default:
	}
	select {
	case v := <-c:
		return v
	case <-time.After(time.Until(until)):
		t.Fatalf("%s did not happen", what)
		panic("unreachable")
	}
}

func TestAProgramGetsTheArgumentsFolderEnvironmentAndSizeItWasStartedWith(t *testing.T) {
	t.Setenv("CONPTY_TEST_HOSTS_OWN", "1")
	s := listen(t)
	c, err := config(s.addr(), "report")
	if err != nil {
		t.Fatal(err)
	}
	c.Args = []string{c.Path, "two words", `a "quoted" one`, `ends in\`}
	c.Dir = t.TempDir()
	c.Env = append(c.Env, "CONPTY_TEST_GIVEN=yes")
	p := s.start(c)
	p.drain()
	got := s.program("report").hello

	if !slices.Equal(got.Args, c.Args) {
		t.Errorf("the arguments are %q, want %q", got.Args, c.Args)
	}
	want, err := os.Stat(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if dir, err := os.Stat(got.Dir); err != nil || !os.SameFile(dir, want) {
		t.Errorf("the folder is %q, want %q", got.Dir, c.Dir)
	}
	if !slices.Contains(got.Env, "CONPTY_TEST_GIVEN=yes") {
		t.Errorf("the environment %q lacks the variable it was given", got.Env)
	}
	if slices.Contains(got.Env, "CONPTY_TEST_HOSTS_OWN=1") {
		t.Errorf("the environment has a variable of the host's own")
	}
	if got.Cols != 100 || got.Rows != 30 {
		t.Errorf("the console is %dx%d, want 100x30", got.Cols, got.Rows)
	}
	if got.PID != p.PID() {
		t.Errorf("PID() = %d, the program is %d", p.PID(), got.PID)
	}
}

func TestWhatIsWrittenReachesTheProgramAndAResizeChangesItsConsole(t *testing.T) {
	s := listen(t)
	p := s.run("report")
	// The console prints its new size, then its screen, with the cursor hidden until the end.
	repainted := p.drainUntil("\x1b[8;40;120t", "\x1b[?25h")
	bot := s.program("report")
	p.enter("hello")
	if got := bot.next(); got.Line != "hello" {
		t.Errorf("the program read %q, want %q", got.Line, "hello")
	}
	if err := p.Resize(120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	// Windows can leave a line typed during a resize unread until the next key.
	within(t, s.until, "the repaint at the new size", repainted)
	p.enter("size")
	if got := bot.next(); got.Cols != 120 || got.Rows != 40 {
		t.Errorf("the console is %dx%d, want 120x40", got.Cols, got.Rows)
	}
}

func TestOutputEndsAfterTheProgramDoesWithWhatItPrintedAndItsStatus(t *testing.T) {
	s := listen(t)
	p := s.run("report")
	out := p.drain()
	s.program("report")
	p.enter("exit 3")
	if status := p.wait(); status != 3 {
		t.Errorf("Wait = %d, want 3", status)
	}
	// Nothing closed the pseudoconsole: the program's own end has to end the output.
	if got := within(t, s.until, "the end of the output", out); !strings.Contains(got, printed) {
		t.Errorf("the pane printed %q, want it to hold %q", got, printed)
	}
}

func TestAnEndedPaneRefusesInputAndTakesBeingEndedAgain(t *testing.T) {
	s := listen(t)
	p := s.run("report")
	p.drain()
	s.program("report")
	p.enter("exit 0")
	p.wait()
	if _, err := p.Write([]byte("into nothing")); !errors.Is(err, os.ErrClosed) {
		t.Errorf("Write = %v, want os.ErrClosed", err)
	}
	for range 2 {
		if err := p.Stop(); err != nil {
			t.Errorf("Stop = %v", err)
		}
		if err := p.Kill(); err != nil {
			t.Errorf("Kill = %v", err)
		}
	}
	// It may refuse, but it must not reach a pseudoconsole that is closed.
	_ = p.Resize(120, 40)
}

func TestStartRefusesAProgramNotNamedByItsAbsolutePath(t *testing.T) {
	// The control: a refusal means nothing unless an absolute path starts.
	s := listen(t)
	s.run("report").drain()
	s.program("report")

	absent := t.TempDir() + `\absent.exe`
	for _, path := range []string{"where", "where.exe", `System32\where.exe`, absent} {
		p, err := conpty.Start(conpty.Config{Path: path, Args: []string{path}, Dir: os.Getenv("SystemRoot"), Cols: 80, Rows: 24,
			Env: []string{"SystemRoot=" + os.Getenv("SystemRoot"), "PATH=" + os.Getenv("PATH")}})
		if err == nil {
			_ = p.Kill()
			p.Wait()
			t.Errorf("Start(%q) started a program", path)
		}
	}
}

func TestStartRefusesABatchFile(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"x.cmd", "x.bat"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("@exit 0\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Windows drops trailing dots and spaces, so each of these names one of the two files.
	for _, name := range []string{"x.cmd", "x.bat", "X.CMD", "x.Bat", "x.cmd.", "x.bat ", "x.cmd . ."} {
		path := dir + `\` + name
		p, err := conpty.Start(conpty.Config{Path: path, Args: []string{path}, Dir: dir, Cols: 80, Rows: 24,
			Env: []string{"SystemRoot=" + os.Getenv("SystemRoot")}})
		if err == nil {
			t.Errorf("Start(%q) started a batch file", name)
			go func() { _, _ = io.Copy(io.Discard, p) }()
			_ = p.Kill()
			p.Wait()
		} else if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "batch file") {
			t.Errorf("Start(%q) = %v, want an error naming the path as a batch file", name, err)
		}
	}
}

func TestTheEnvironmentIsCleanedAsOsExecCleansIt(t *testing.T) {
	s := listen(t)
	c, err := config(s.addr(), "report")
	if err != nil {
		t.Fatal(err)
	}
	// Should the environment arrive empty, the program has no role, and must not run the suite again.
	c.Args = []string{c.Path, "-test.run=^$"}
	c.Env = append([]string{""}, c.Env...)
	c.Env = append(c.Env, "Path=first", `=C:=C:\somewhere`, "PATH=last")
	s.start(c).drain()
	got := s.program("report").hello.Env

	for _, want := range []string{"PATH=last", `=C:=C:\somewhere`} {
		if !slices.Contains(got, want) {
			t.Errorf("the environment %q lacks %q", got, want)
		}
	}
	if slices.Contains(got, "Path=first") {
		t.Errorf("the environment %q holds both spellings of PATH", got)
	}
}

func TestStartRefusesANULInTheEnvironment(t *testing.T) {
	c, err := config("", "report")
	if err != nil {
		t.Fatal(err)
	}
	// The second A overrides the first, which is refused all the same.
	c.Args = []string{c.Path, "-test.run=^$"}
	c.Env = append(c.Env, "A=1\x00", "A=2")
	p, err := conpty.Start(c)
	if err == nil {
		t.Error("Start took an entry with a NUL")
		go func() { _, _ = io.Copy(io.Discard, p) }()
		_ = p.Kill()
		p.Wait()
	} else if !strings.Contains(err.Error(), "NUL") {
		t.Errorf("Start = %v, want an error naming the NUL", err)
	}
}

func TestStopEndsAProgramThatHeedsTheClose(t *testing.T) {
	s := listen(t)
	p := s.run("report")
	p.drain()
	bot := s.program("report")
	if err := p.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	p.wait()
	bot.gone()
}

func TestKillEndsAProgramThatIgnoresTheCloseAndAllItStarted(t *testing.T) {
	s := listen(t)
	p := s.run("ignores")
	p.drain()
	stubborn, left := s.program("ignores"), s.program("lingers")
	if err := p.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m := stubborn.next(); !m.Closed {
		t.Fatalf("the program was not told of the close: %+v", m)
	}
	stubbornEnded, leftEnded := stubborn.hold(), left.hold()
	if !childproc.Alive(stubborn.hello.PID) {
		t.Fatal("Stop ended a program that ignores the close")
	}
	if err := p.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	p.wait()
	stubbornEnded()
	leftEnded()
	stubborn.gone()
	left.gone()
}

// No Stop first: Windows ends a program some seconds after a close it ignores, which would hide a Kill that does nothing.
func TestKillAloneEndsThePaneAndAllItStarted(t *testing.T) {
	s := listen(t)
	p := s.run("ignores")
	out := p.drain()
	stubborn, left := s.program("ignores"), s.program("lingers")
	stubbornEnded, leftEnded := stubborn.hold(), left.hold()
	if err := p.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	p.wait()
	stubbornEnded()
	leftEnded()
	stubborn.gone()
	left.gone()
	within(t, s.until, "the end of the output", out)
}

func TestAProgramThatEndsLeavesNothingOfItsOwnRunning(t *testing.T) {
	s := listen(t)
	p := s.run("leaves")
	p.drain()
	bot, left := s.program("leaves"), s.program("lingers")
	leftEnded := left.hold()
	p.enter("exit 0")
	p.wait()
	leftEnded()
	bot.gone()
	left.gone()
}

func TestAPaneWhoseOutputNobodyReadsStillEnds(t *testing.T) {
	s := listen(t)
	p := s.run("floods")
	// Read up to the flood itself, past what the console writes on its own, and no further.
	first := make(chan error, 1)
	go func() {
		var out []byte
		for chunk := make([]byte, 4096); !bytes.Contains(out, []byte("xxxxxxxx")); {
			n, err := p.Read(chunk)
			if err != nil {
				first <- err
				return
			}
			out = append(out, chunk[:n]...)
		}
		first <- nil
	}()
	if err := within(t, s.until, "the flood", first); err != nil {
		t.Fatalf("Read: %v", err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- p.Stop() }()
	if err := within(t, s.until, "the return of Stop", stopped); err != nil {
		t.Errorf("Stop: %v", err)
	}
	if err := p.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	p.wait()
}

func TestAHostThatDiesTakesItsPanesWithIt(t *testing.T) {
	s := listen(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	host := exec.Command(self)
	host.Env = append(os.Environ(), roleVar+"=host", addrVar+"="+s.addr())
	var stderr bytes.Buffer
	host.Stderr = &stderr
	// Its job ends the host and its pane with this process, if no cleanup gets to.
	tree := childproc.New(host)
	if err := tree.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = host.Process.Kill()
		_ = host.Wait()
		_ = tree.Close()
		if t.Failed() && stderr.Len() > 0 {
			t.Logf("the host said: %s", &stderr)
		}
	})
	program, left := s.program("ignores"), s.program("lingers")
	// No cleanup of the host's runs: only the closing of its handles can end the panes.
	if err := host.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// A pane told of the close may report it before it ends.
	for {
		var m said
		if err := program.from.Decode(&m); err != nil {
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() {
				t.Errorf("the pane's program outlived its host")
			}
			break
		}
	}
	left.gone()
}

// MaxLine is what a launch is refused against, so it must be exactly what CreateProcess takes.
func TestTheLongestCommandLineStartsAndOneMoreDoesNot(t *testing.T) {
	c, err := config("127.0.0.1:1", "lingers")
	if err != nil {
		t.Fatal(err)
	}
	// An empty argument is written as "" and a padded one bare, so the two quotes count toward the padding.
	long := func(length int) []string {
		empty := conpty.LineLength(append(slices.Clone(c.Args), ""))
		return append(slices.Clone(c.Args), strings.Repeat("x", length-empty+2))
	}
	for _, over := range []int{0, 1} {
		c := c
		c.Args = long(conpty.MaxLine + over)
		if n := conpty.LineLength(c.Args); n != conpty.MaxLine+over {
			t.Fatalf("line of %d units, want %d", n, conpty.MaxLine+over)
		}
		p, err := conpty.Start(c)
		if err == nil {
			_ = p.Kill()
			p.Wait()
		}
		if (err == nil) != (over == 0) {
			t.Errorf("Start with %d units over the limit = %v", over, err)
		}
	}
}
