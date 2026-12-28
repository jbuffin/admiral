package winservice

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/childenv"
)

// Copies of this test binary stand in for admiralw.exe and the admiral.exe it starts.
func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "admiralw.exe":
		os.Exit(fakeSupervisor())
	case "admiral.exe":
		// Outlives its supervisor, as a server does while it drains.
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt)
		<-stop
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeSupervisor() int {
	cmd := exec.Command(filepath.Join(filepath.Dir(os.Args[0]), "admiral.exe"), SupervisedFlag)
	cmd.Env = childenv.Base()
	if err := cmd.Start(); err != nil {
		return 1
	}
	fmt.Println(cmd.Process.Pid)
	_, _ = io.Copy(io.Discard, os.Stdin)
	return 0
}

func copyAs(t *testing.T, path string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func pids(procs []Proc) []int {
	var out []int
	for _, p := range procs {
		out = append(out, p.PID())
	}
	return out
}

func TestTheProcessTableFindsASupervisorAndItsServerAndEndsThem(t *testing.T) {
	dir := t.TempDir()
	copyAs(t, filepath.Join(dir, "admiralw.exe"))
	copyAs(t, filepath.Join(dir, "admiral.exe"))
	cmd := exec.Command(filepath.Join(dir, "admiralw.exe"))
	cmd.Env = childenv.Base()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	server, err := os.FindProcess(child)
	if err != nil {
		t.Fatal(err)
	}
	// Waited for, so the folder's programs are free to delete.
	t.Cleanup(func() {
		_ = server.Kill()
		_, _ = server.Wait()
	})

	// An admiral.exe nobody supervises, as one run in a terminal is.
	unmarked := exec.Command(filepath.Join(dir, "admiral.exe"))
	unmarked.Env = childenv.Base()
	if err := unmarked.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = unmarked.Process.Kill()
		_, _ = unmarked.Process.Wait()
	})

	sid, err := CurrentSID()
	if err != nil {
		t.Fatal(err)
	}
	supervisors, err := System{}.Supervisors(sid, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(supervisors, func(p Proc) bool { return p.PID() == cmd.Process.Pid })
	if i < 0 {
		t.Fatalf("supervisors %v lack %d", pids(supervisors), cmd.Process.Pid)
	}
	supervisor := supervisors[i]
	defer supervisor.Close()
	if others, err := (System{}).Supervisors("S-1-5-18", time.Minute); err == nil && slices.Contains(pids(others), cmd.Process.Pid) {
		t.Error("listed as another user's")
	}
	if err := supervisor.Kill(); err != nil {
		t.Fatal(err)
	}
	if !supervisor.Wait(time.Minute) {
		t.Fatal("the supervisor did not end")
	}
	// The server is still found once its supervisor has gone.
	servers, err := System{}.Servers(sid, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pids(servers), []int{child}) {
		t.Fatalf("servers = %v, want %d", pids(servers), child)
	}
	defer servers[0].Close()
	if servers[0].Wait(0) {
		t.Error("the server ended with its supervisor")
	}
	if err := servers[0].Kill(); err != nil {
		t.Fatal(err)
	}
	if !servers[0].Wait(time.Minute) {
		t.Error("the server was not terminated")
	}
}

// Asked while it is on its way out, a server is listed or has ended: never a failure, never gone too soon.
func TestAServerThatWasJustKilledIsListedOrHasEnded(t *testing.T) {
	dir := t.TempDir()
	copyAs(t, filepath.Join(dir, "admiral.exe"))
	cmd := exec.Command(filepath.Join(dir, "admiral.exe"), SupervisedFlag)
	cmd.Env = childenv.Base()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	p, ok, err := open(uint32(cmd.Process.Pid))
	if err != nil || !ok {
		t.Fatalf("open: %v %v", ok, err)
	}
	defer p.Close()
	sid, err := CurrentSID()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Fatal(err)
	}
	servers, err := System{}.Servers(sid, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range servers {
		defer s.Close()
	}
	if !slices.Contains(pids(servers), cmd.Process.Pid) && !p.Wait(0) {
		t.Error("left out before it had ended")
	}
}

// A task of its own name, never the user's: this is whether a standard user may register what XML writes.
func TestTaskSchedulerAcceptsTheTaskForAStandardUser(t *testing.T) {
	if os.Getenv("ADMIRAL_TEST_REGISTERS_TASK") != "1" {
		t.Skip("registers a real scheduled task; ADMIRAL_TEST_REGISTERS_TASK=1 opts in")
	}
	sid, err := CurrentSID()
	if err != nil {
		t.Fatal(err)
	}
	name := Folder + "test-" + strconv.Itoa(os.Getpid())
	file := filepath.Join(t.TempDir(), "task.xml")
	task := Task{SID: sid, Program: filepath.Join(filepath.Dir(SchtasksPath()), "where.exe"), Home: t.TempDir()}
	if err := os.WriteFile(file, task.XML(), 0o600); err != nil {
		t.Fatal(err)
	}
	schtasks := func(args ...string) (int, string) {
		cmd := exec.Command(SchtasksPath(), args...)
		cmd.Env = childenv.Base()
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	t.Cleanup(func() { schtasks("/Delete", "/TN", name, "/F") })
	if code, out := schtasks("/Create", "/TN", name, "/XML", file, "/F"); code != 0 {
		t.Fatalf("create: exit %d: %s", code, out)
	}
	code, out := schtasks("/Query", "/TN", name, "/XML")
	if code != 0 {
		t.Fatalf("read back: exit %d: %s", code, out)
	}
	registered(t, out, task)
	// How a scheduler that can't answer is told from a task that isn't there.
	if code, out := schtasks("/Query", "/FO", "CSV", "/NH"); code != 0 {
		t.Errorf("query all: exit %d: %s", code, out)
	}
	// A runner has nobody logged on, so whether the program runs is not asserted.
	for _, verb := range []string{"/Run", "/End"} {
		code, out := schtasks(verb, "/TN", name)
		t.Logf("%s: exit %d: %s", verb, code, out)
	}
	if code, out := schtasks("/Delete", "/TN", name, "/F"); code != 0 {
		t.Errorf("delete: exit %d: %s", code, out)
	}
	if code, _ := schtasks("/Query", "/TN", name); code == 0 {
		t.Error("still there after delete")
	}
}

// registered checks what Task Scheduler kept of task.
func registered(t *testing.T, readBack string, task Task) {
	t.Helper()
	d, err := ReadDefinition(readBack)
	if err != nil {
		t.Fatal(err)
	}
	if !d.RunsOnlyAs(task.SID) || d.Principals[0].LogonType != "InteractiveToken" {
		t.Errorf("principals = %+v", d.Principals)
	}
	if len(d.Logon) != 1 {
		t.Fatalf("logon triggers = %+v", d.Logon)
	}
	// Printed as MACHINE\user, though registered as a SID.
	user := d.Logon[0].UserID
	if !strings.HasPrefix(user, "S-1-") {
		sid, _, _, err := windows.LookupSID("", user)
		if err != nil {
			t.Fatal(err)
		}
		user = sid.String()
	}
	if user != task.SID {
		t.Errorf("logon trigger for %q, want the user", d.Logon[0].UserID)
	}
	want := Settings{Instances: "IgnoreNew", NotOnBatteries: "false", StopOnBatteries: "false", TimeLimit: "PT0S",
		Priority: "4", RestartInterval: "PT1M", RestartCountLimit: "3"}
	if d.Settings != want {
		t.Errorf("settings = %+v, want %+v", d.Settings, want)
	}
	if d.Command != task.Program || d.Home() != task.Home {
		t.Errorf("runs %q %q, want %q with home %q", d.Command, d.Arguments, task.Program, task.Home)
	}
}
