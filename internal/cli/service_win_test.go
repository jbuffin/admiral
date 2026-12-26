// Tests of `admiral service` on Windows against a fake Task Scheduler and process table.
package cli

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/jbuffin/admiral/internal/winservice"
)

const (
	mySID    = "S-1-5-21-1000-2000-3000-1001"
	otherSID = "S-1-5-21-1000-2000-3000-1002"
)

// windowsMachine logs every schtasks call and every wait and kill in one list, so their order shows.
type windowsMachine struct {
	t        *testing.T
	log      []string
	tasks    map[string]string // name to the XML it was created from
	refuse   map[string]bool   // a schtasks call, as "/Create name", that exits 1
	running  map[string]bool   // SIDs with a supervisor
	serving  map[string]bool   // SIDs with a supervised server
	lingers  bool              // the supervisor outlives its task
	dud      bool              // a run task brings no supervisor up
	slept    time.Duration     // on the clock the test moves
	starting int               // sleeps until the run task's supervisor is up
	stubborn bool              // the server outlives the wait
	respawns bool              // the supervisor starts another server just before it ends
	ended    bool              // whether a supervisor has been waited for
	elevated bool
	program  string // the running admiral.exe
	home     string
	// what another account can change, and the programs that was asked about
	replaceable, checked []string
	// what a look at the process table fails with
	noSupervisors, noServers error
	survives                 bool     // the server outlives being terminated
	bounds                   []string // how long each look gave a process it couldn't read
}

func newWindowsMachine(t *testing.T) *windowsMachine {
	t.Helper()
	m := &windowsMachine{t: t, tasks: map[string]string{}, refuse: map[string]bool{}, running: map[string]bool{}, serving: map[string]bool{}, home: t.TempDir()}
	install := t.TempDir()
	m.program = filepath.Join(install, "admiral.exe")
	m.file(m.program)
	m.file(filepath.Join(install, "admiralw.exe"))
	prevOS, prevRun, prevProcs, prevSID, prevElevated, prevExe := serviceOS, winSchtasks, winProcesses, winSID, winElevated, winExecutable
	serviceOS = "windows"
	prevNow, prevSleep := winNow, winSleep
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	winNow = func() time.Time { return at.Add(m.slept) }
	winSleep = func(d time.Duration) {
		m.slept += d
		if m.starting > 0 {
			if m.starting--; m.starting == 0 {
				m.up(mySID)
			}
		}
	}
	t.Cleanup(func() { winNow, winSleep = prevNow, prevSleep })
	prevReplaceable := winReplaceable
	winReplaceable = func(programs ...string) ([]string, error) {
		m.checked = programs
		return m.replaceable, nil
	}
	t.Cleanup(func() { winReplaceable = prevReplaceable })
	winSchtasks = m.schtasks
	winProcesses = m
	winSID = func() (string, error) { return mySID, nil }
	winElevated = func() bool { return m.elevated }
	winExecutable = func() (string, error) { return m.program, nil }
	t.Cleanup(func() {
		serviceOS, winSchtasks, winProcesses, winSID, winElevated, winExecutable = prevOS, prevRun, prevProcs, prevSID, prevElevated, prevExe
	})
	t.Setenv("ADMIRAL_HOME", m.home)
	return m
}

func (m *windowsMachine) file(path string) {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		m.t.Fatal(err)
	}
}

func (m *windowsMachine) schtasks(args ...string) (int, string, error) {
	verb, name := args[0], ""
	if args[1] == "/TN" {
		name = args[2]
	}
	call := verb + " " + name
	m.log = append(m.log, call)
	if m.refuse[call] {
		return 1, "ERROR: refused", nil
	}
	_, found := m.tasks[name]
	switch verb {
	case "/Create":
		b, err := os.ReadFile(args[4])
		if err != nil {
			m.t.Fatal(err)
		}
		u := make([]uint16, len(b)/2-1)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(b[2+2*i:])
		}
		m.tasks[name] = string(utf16.Decode(u))
		return 0, "", nil
	case "/Query":
		if name == "" {
			return 0, "", nil
		}
		if slices.Contains(args, "/XML") && found {
			return 0, m.tasks[name], nil
		}
		if name == winservice.Folder {
			var rows []string
			for n := range m.tasks {
				if strings.HasPrefix(n, winservice.Folder) {
					rows = append(rows, `"`+n+`","N/A","Bereit"`)
				}
			}
			if len(rows) == 0 {
				return 1, "ERROR: nothing", nil
			}
			return 0, "\r\n" + strings.Join(rows, "\r\n") + "\r\n", nil
		}
	}
	if !found {
		return 1, "ERROR: The system cannot find the file specified.", nil
	}
	switch verb {
	case "/Delete":
		delete(m.tasks, name)
	case "/Run":
		if !m.dud && m.starting == 0 {
			m.up(sidOf(name))
		}
	}
	return 0, "", nil
}

// register gives sid the task install would have.
func (m *windowsMachine) register(sid string) {
	m.tasks[winservice.Name(sid)] = string(winservice.Task{SID: sid, Program: `C:\admiral\admiralw.exe`}.XML())
}

// up gives sid a supervisor with its server.
func (m *windowsMachine) up(sid string) { m.running[sid], m.serving[sid] = true, true }

func sidOf(task string) string { return task[strings.Index(task, "S-1-"):] }

type fakeProc struct {
	m    *windowsMachine
	pid  int
	name string
	sid  string
}

func (p fakeProc) PID() int { return p.pid }
func (p fakeProc) Close()   {}
func (p fakeProc) Kill() error {
	p.m.log = append(p.m.log, "kill "+p.name)
	if p.name == "admiralw" {
		p.m.lingers = false
	} else if !p.m.survives {
		p.m.stubborn = false
	}
	return nil
}
func (p fakeProc) Wait(d time.Duration) bool {
	p.m.log = append(p.m.log, fmt.Sprintf("wait %s %s", p.name, d))
	if p.name == "admiralw" {
		if p.m.lingers {
			return false
		}
		p.m.running[p.sid], p.m.ended = false, true
		return true
	}
	if p.name == "server" && p.m.stubborn {
		return false
	}
	p.m.serving[p.sid] = false
	return true
}

func (m *windowsMachine) Supervisors(sid string, within time.Duration) ([]winservice.Proc, error) {
	m.bounds = append(m.bounds, "admiralw "+within.String())
	if m.noSupervisors != nil {
		return nil, m.noSupervisors
	}
	if !m.running[sid] {
		return nil, nil
	}
	return []winservice.Proc{fakeProc{m, 10, "admiralw", sid}}, nil
}

func (m *windowsMachine) Servers(sid string, within time.Duration) ([]winservice.Proc, error) {
	m.bounds = append(m.bounds, "server "+within.String())
	if m.noServers != nil {
		return nil, m.noServers
	}
	if !m.serving[sid] {
		return nil, nil
	}
	servers := []winservice.Proc{fakeProc{m, 11, "server", sid}}
	if m.respawns && m.ended {
		servers = append(servers, fakeProc{m, 12, "new server", sid})
	}
	return servers, nil
}

func (m *windowsMachine) run(verb string) (string, error) {
	m.t.Helper()
	m.log = nil
	var out bytes.Buffer
	err := Service([]string{verb}, IO{Out: &out, Err: &out})
	return out.String(), err
}

func (m *windowsMachine) mustRun(verb string) string {
	m.t.Helper()
	out, err := m.run(verb)
	if err != nil {
		m.t.Fatalf("service %s: %v", verb, err)
	}
	return out
}

// calls is the log without the lookups, which are not what a test is about.
func (m *windowsMachine) calls() []string {
	return slices.DeleteFunc(slices.Clone(m.log), func(c string) bool { return strings.HasPrefix(c, "/Query") })
}

func (m *windowsMachine) want(calls ...string) {
	m.t.Helper()
	if got := m.calls(); !slices.Equal(got, calls) {
		m.t.Errorf("calls = %q, want %q", got, calls)
	}
}

var (
	mine  = winservice.Name(mySID)
	other = winservice.Name(otherSID)
	// What ending a running task and waiting for its processes looks like.
	ended = []string{"/End " + mine, "wait admiralw 15s", "wait server 15s"}
)

func TestServiceOnWindowsInstallRegistersTheUsersTaskAndRunsIt(t *testing.T) {
	m := newWindowsMachine(t)
	out := m.mustRun("install")
	m.want("/Create "+mine, "/Run "+mine)
	program, err := filepath.EvalSymlinks(m.program)
	if err != nil {
		t.Fatal(err)
	}
	admiralw := filepath.Join(filepath.Dir(program), "admiralw.exe")
	for _, want := range []string{"<Command>" + admiralw + "</Command>", "--home &#34;" + m.home + "&#34;", "<UserId>" + mySID + "</UserId>"} {
		if !strings.Contains(m.tasks[mine], want) {
			t.Errorf("task lacks %s:\n%s", want, m.tasks[mine])
		}
	}
	if !strings.Contains(out, "start at logon") || !strings.Contains(out, filepath.Join(m.home, "logs", "admiral.log")) {
		t.Errorf("output = %q", out)
	}
}

func TestServiceOnWindowsInstallWithNoHomeSetPassesNone(t *testing.T) {
	m := newWindowsMachine(t)
	t.Setenv("ADMIRAL_HOME", "")
	t.Setenv("HOME", m.home)
	t.Setenv("USERPROFILE", m.home)
	m.mustRun("install")
	if strings.Contains(m.tasks[mine], "--home") {
		t.Errorf("task passes a home nobody set:\n%s", m.tasks[mine])
	}
}

func TestServiceOnWindowsInstallStopsARunningAdmiralBeforeItReplacesTheTask(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine] = "old"
	m.up(mySID)
	m.mustRun("install")
	m.want(append(slices.Clone(ended), "/Create "+mine, "/Run "+mine)...)
}

func TestServiceOnWindowsInstallRefusesWithoutAdmiralwBesideIt(t *testing.T) {
	m := newWindowsMachine(t)
	if err := os.Remove(filepath.Join(filepath.Dir(m.program), "admiralw.exe")); err != nil {
		t.Fatal(err)
	}
	_, err := m.run("install")
	if err == nil || !strings.Contains(err.Error(), "admiralw.exe is not beside") {
		t.Errorf("err = %v", err)
	}
	m.want()
}

func TestServiceOnWindowsInstallRefusesTheCopyInTheHomesBin(t *testing.T) {
	m := newWindowsMachine(t)
	m.program = filepath.Join(m.home, "bin", "admiral.exe")
	m.file(m.program)
	_, err := m.run("install")
	if err == nil || !strings.Contains(err.Error(), "installed admiral.exe") {
		t.Errorf("err = %v", err)
	}
	m.want()
}

func TestServiceOnWindowsFallsBackToARootTaskWhenTheFolderIsRefused(t *testing.T) {
	m := newWindowsMachine(t)
	m.refuse["/Create "+mine] = true
	m.mustRun("install")
	root := winservice.RootName(mySID)
	m.want("/Create "+mine, "/Create "+root, "/Run "+root)
	m.mustRun("start")
	m.want("/Run " + root)
}

func TestServiceOnWindowsInstallReportsWhatSchtasksSaidWhenItRefuses(t *testing.T) {
	m := newWindowsMachine(t)
	m.refuse["/Create "+mine], m.refuse["/Create "+winservice.RootName(mySID)] = true, true
	_, err := m.run("install")
	if err == nil || !strings.Contains(err.Error(), "schtasks /Create") || !strings.Contains(err.Error(), "ERROR: refused") {
		t.Errorf("err = %v", err)
	}
}

func TestServiceOnWindowsStartRunsTheTask(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine] = "x"
	if out := m.mustRun("start"); !strings.Contains(out, "start done") {
		t.Errorf("output = %q", out)
	}
	m.want("/Run " + mine)
}

func TestServiceOnWindowsStopWaitsForTheServerToDrain(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine] = "x"
	m.up(mySID)
	out := m.mustRun("stop")
	m.want(ended...)
	if strings.Contains(out, "terminated") {
		t.Errorf("output = %q", out)
	}
}

func TestServiceOnWindowsStopAlsoWaitsForAServerStartedWhileItWasStopping(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine], m.respawns = "x", true
	m.up(mySID)
	m.mustRun("stop")
	m.want(append(slices.Clone(ended), "wait new server 15s")...)
}

func TestServiceOnWindowsStopTerminatesAServerThatDoesNotDrainAndSaysSo(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine], m.stubborn = "x", true
	m.up(mySID)
	out := m.mustRun("stop")
	m.want(append(slices.Clone(ended), "kill server", "wait server 15s")...)
	if !strings.Contains(out, "didn't stop within 15s, so it was terminated") {
		t.Errorf("output = %q", out)
	}
}

func TestServiceOnWindowsStopWaitsForAServerWhoseAdmiralwHasGone(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine], m.serving[mySID] = "x", true
	m.mustRun("stop")
	m.want("/End "+mine, "wait server 15s")
}

func TestServiceOnWindowsInstallAndUninstallWaitForAServerLeftWithNoTask(t *testing.T) {
	for verb, then := range map[string][]string{"install": {"/Create " + mine, "/Run " + mine}, "uninstall": nil} {
		m := newWindowsMachine(t)
		m.serving[mySID] = true
		m.mustRun(verb)
		m.want(append([]string{"wait server 15s"}, then...)...)
	}
}

func TestServiceOnWindowsStopTerminatesAnAdmiralwThatOutlivesItsTask(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine], m.lingers = "x", true
	m.up(mySID)
	out := m.mustRun("stop")
	m.want("/End "+mine, "wait admiralw 15s", "kill admiralw", "wait admiralw 15s", "wait server 15s")
	if !strings.Contains(out, "admiralw didn't stop") {
		t.Errorf("output = %q", out)
	}
}

func TestServiceOnWindowsRestartStopsThenRuns(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine] = "x"
	m.up(mySID)
	m.mustRun("restart")
	m.want(append(slices.Clone(ended), "/Run "+mine)...)
}

func TestServiceOnWindowsStopReportsAFailedEnd(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine], m.refuse["/End "+mine] = "x", true
	m.up(mySID)
	_, err := m.run("restart")
	if err == nil || !strings.Contains(err.Error(), "schtasks /End") {
		t.Errorf("err = %v", err)
	}
	m.want("/End " + mine)
}

func TestServiceOnWindowsControlNeedsAnInstalledTask(t *testing.T) {
	for _, verb := range []string{"start", "stop", "restart"} {
		m := newWindowsMachine(t)
		m.tasks[other] = "x"
		_, err := m.run(verb)
		if err == nil || !strings.Contains(err.Error(), "admiral service install") {
			t.Errorf("%s: err = %v", verb, err)
		}
		m.want()
	}
}

func TestServiceOnWindowsElevatedActsOnTheCallersTaskFirst(t *testing.T) {
	m := newWindowsMachine(t)
	m.elevated = true
	m.register(mySID)
	m.register(otherSID)
	m.mustRun("start")
	m.want("/Run " + mine)
}

func TestServiceOnWindowsElevatedActsOnTheOnlyTaskInTheFolder(t *testing.T) {
	m := newWindowsMachine(t)
	m.elevated = true
	m.register(otherSID)
	m.up(otherSID)
	m.mustRun("stop")
	m.want("/End "+other, "wait admiralw 15s", "wait server 15s")
}

func TestServiceOnWindowsElevatedRefusesWhenItCannotTellWhoseServiceItIs(t *testing.T) {
	for name, tasks := range map[string][]string{"none": nil, "two": {other, winservice.Name(otherSID + "9")}} {
		m := newWindowsMachine(t)
		m.elevated = true
		for _, task := range tasks {
			m.tasks[task] = "x"
		}
		_, err := m.run("stop")
		if err == nil || !strings.Contains(err.Error(), "can't tell whose service this is") || !strings.Contains(err.Error(), "normal terminal") {
			t.Errorf("%s: err = %v", name, err)
		}
		m.want()
	}
}

func TestServiceOnWindowsElevatedLeavesATaskThatRunsAsSomeoneElse(t *testing.T) {
	for name, xml := range map[string]string{
		"another user's": string(winservice.Task{SID: mySID, Program: `C:\a.exe`}.XML()),
		"elevated":       `<Task><Principals><Principal><UserId>` + otherSID + `</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals></Task>`,
		"unreadable":     "ERROR: x",
	} {
		for _, verb := range []string{"start", "stop", "restart"} {
			m := newWindowsMachine(t)
			m.elevated, m.tasks[other] = true, xml
			m.up(otherSID)
			if _, err := m.run(verb); err == nil || !strings.Contains(err.Error(), other) {
				t.Errorf("%s, %s: err = %v", name, verb, err)
			}
			m.want()
		}
	}
}

func TestServiceOnWindowsAFailedQueryIsNotAMissingService(t *testing.T) {
	for _, verb := range []string{"install", "uninstall", "status", "start", "stop", "restart"} {
		m := newWindowsMachine(t)
		m.refuse["/Query "+mine], m.refuse["/Query "+winservice.RootName(mySID)], m.refuse["/Query "] = true, true, true
		out, err := m.run(verb)
		if err == nil || !strings.Contains(err.Error(), "schtasks /Query") {
			t.Errorf("%s: err = %v, output = %q", verb, err, out)
		}
		m.want()
	}
}

func TestServiceOnWindowsWaitsForAdmiralwToComeUp(t *testing.T) {
	m := newWindowsMachine(t)
	m.register(mySID)
	m.starting = 3
	if out := m.mustRun("start"); !strings.Contains(out, "start done") || m.slept == 0 || m.slept >= 10*time.Second {
		t.Errorf("output = %q after %s", out, m.slept)
	}
}

func TestServiceOnWindowsSaysWhereToLookWhenAdmiralwNeverComesUp(t *testing.T) {
	for _, verb := range []string{"install", "start", "restart"} {
		m := newWindowsMachine(t)
		home := t.TempDir()
		m.dud = true
		if verb != "install" {
			m.tasks[mine] = string(winservice.Task{SID: mySID, Program: `C:\a.exe`, Home: home}.XML())
		} else {
			home = m.home
		}
		out, err := m.run(verb)
		if err == nil || !strings.Contains(err.Error(), filepath.Join(home, "logs", "admiral.log")) || !strings.Contains(err.Error(), "data folder "+home) {
			t.Errorf("%s: err = %v, output = %q", verb, err, out)
		}
		if strings.Contains(out, "done") || strings.Contains(out, "start at logon") || m.slept != 10*time.Second {
			t.Errorf("%s: output = %q after %s", verb, out, m.slept)
		}
	}
}

func TestServiceOnWindowsNamesTheDefaultFolderOfATaskThatPassesNone(t *testing.T) {
	m := newWindowsMachine(t)
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("USERPROFILE", user)
	m.register(mySID)
	m.dud = true
	if _, err := m.run("start"); err == nil || !strings.Contains(err.Error(), "data folder "+filepath.Join(user, ".admiral")) {
		t.Errorf("own task: err = %v", err)
	}
	m = newWindowsMachine(t)
	m.elevated, m.dud = true, true
	m.register(otherSID)
	if _, err := m.run("start"); err == nil || !strings.Contains(err.Error(), `%USERPROFILE%\.admiral of that account`) {
		t.Errorf("another account's: err = %v", err)
	}
}

func TestServiceOnWindowsInstallWarnsWhenAnotherAccountCanReplaceWhatItRuns(t *testing.T) {
	m := newWindowsMachine(t)
	if out := m.mustRun("install"); strings.Contains(out, "warning") {
		t.Errorf("out = %q", out)
	}
	m.replaceable = []string{`C:\tools`}
	if out := m.mustRun("install"); !strings.Contains(out, `warning: another account can change C:\tools`) {
		t.Errorf("out = %q", out)
	}
	folder, err := filepath.EvalSymlinks(filepath.Dir(m.program))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(folder, "admiralw.exe"), filepath.Join(folder, "admiral.exe")}; !slices.Equal(m.checked, want) {
		t.Errorf("checked %v, want %v", m.checked, want)
	}
}

func TestServiceOnWindowsAFailureAfterTheStopSaysTheServiceIsStopped(t *testing.T) {
	const stopped = "Admiral's service is stopped; start it with: admiral service "
	m := newWindowsMachine(t)
	m.tasks[mine] = "old"
	m.up(mySID)
	m.noServers = errors.New("look at process 7")
	for _, verb := range []string{"restart", "install"} {
		_, err := m.run(verb)
		if err == nil || !strings.Contains(err.Error(), "look at process 7") || !strings.Contains(err.Error(), stopped+"start") {
			t.Errorf("%s: err = %v", verb, err)
		}
		m.up(mySID)
	}
	for _, verb := range []string{"stop", "uninstall"} {
		if _, err := m.run(verb); err == nil || strings.Contains(err.Error(), stopped) {
			t.Errorf("%s: err = %v", verb, err)
		}
		m.up(mySID)
	}

	// With no task there is nothing for start to run.
	delete(m.tasks, mine)
	if _, err := m.run("install"); err == nil || !strings.Contains(err.Error(), stopped+"install") {
		t.Errorf("install with no task: err = %v", err)
	}

	// Nothing was stopped yet.
	m.tasks[mine], m.noServers, m.noSupervisors = "old", nil, errors.New("look at process 8")
	for _, verb := range []string{"restart", "install"} {
		if _, err := m.run(verb); err == nil || strings.Contains(err.Error(), "stopped") {
			t.Errorf("%s: err = %v", verb, err)
		}
	}
}

func TestServiceOnWindowsDoesNotSayStoppedWhileTheServerIsStillRunning(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine], m.stubborn, m.survives = "old", true, true
	for _, verb := range []string{"restart", "install"} {
		m.up(mySID)
		_, err := m.run(verb)
		if err == nil || !strings.Contains(err.Error(), "it is still running") || strings.Contains(err.Error(), "stopped") {
			t.Errorf("%s: err = %v", verb, err)
		}
	}
}

func TestServiceOnWindowsGivesAnUnreadableProcessTheStopOrStartBoundToEnd(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine] = "old"
	m.up(mySID)
	if _, err := m.run("restart"); err != nil {
		t.Fatal(err)
	}
	// The last is the wait for the new admiralw, within what is left of the start.
	want := []string{"admiralw " + stopWait.String(), "server " + stopWait.String(), "admiralw " + startWait.String()}
	if !slices.Equal(m.bounds, want) {
		t.Errorf("bounds = %q, want %q", m.bounds, want)
	}
}

func TestServiceOnWindowsSaysItMayNotBeRunningWhenItCannotLookAfterTheRun(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine] = "old"
	m.noSupervisors = errors.New("look at process 9")
	_, err := m.run("start")
	if err == nil || !strings.Contains(err.Error(), "may not be running; start it with: admiral service start") {
		t.Errorf("err = %v", err)
	}
}

func TestServiceOnWindowsRunsTheOldTaskAgainWhenTheNewOneIsRefused(t *testing.T) {
	root := winservice.RootName(mySID)
	m := newWindowsMachine(t)
	m.tasks[mine] = "old"
	m.up(mySID)
	m.refuse["/Create "+mine], m.refuse["/Create "+root] = true, true
	_, err := m.run("install")
	if err == nil || !strings.Contains(err.Error(), "schtasks /Create") {
		t.Errorf("err = %v", err)
	}
	m.want(append(slices.Clone(ended), "/Create "+mine, "/Create "+root, "/Run "+mine)...)

	m.up(mySID)
	m.refuse["/Run "+mine] = true
	if _, err := m.run("install"); err == nil || !strings.Contains(err.Error(), "schtasks /Create") || !strings.Contains(err.Error(), "schtasks /Run") {
		t.Errorf("err = %v", err)
	}

	m.running[mySID], m.serving[mySID], m.refuse["/Run "+mine] = false, false, false
	_, _ = m.run("install")
	m.want("/End "+mine, "/Create "+mine, "/Create "+root)
}

func TestServiceOnWindowsUninstallStopsThenDeletesOnlyTheUsersTask(t *testing.T) {
	m := newWindowsMachine(t)
	m.tasks[mine], m.tasks[other] = "x", "x"
	m.up(mySID)
	out := m.mustRun("uninstall")
	m.want(append(slices.Clone(ended), "/Delete "+mine)...)
	if _, kept := m.tasks[other]; !kept || !strings.Contains(out, "no longer start at logon") {
		t.Errorf("tasks = %v, output = %q", m.tasks, out)
	}
	m.mustRun("uninstall")
	m.want()
}

func TestServiceOnWindowsStatus(t *testing.T) {
	m := newWindowsMachine(t)
	if out := m.mustRun("status"); !strings.Contains(out, "Service: not installed") {
		t.Errorf("output = %q", out)
	}
	m.tasks[mine] = "x"
	if out := m.mustRun("status"); !strings.Contains(out, "Service: installed, not running") {
		t.Errorf("output = %q", out)
	}
	m.up(mySID)
	if out := m.mustRun("status"); !strings.Contains(out, "Service: installed, running") {
		t.Errorf("output = %q", out)
	}
}

func TestServiceOnWindowsReportsSchtasksThatCannotRun(t *testing.T) {
	m := newWindowsMachine(t)
	winSchtasks = func(...string) (int, string, error) { return 0, "", errors.New("no schtasks") }
	for _, verb := range []string{"install", "uninstall", "status", "start", "stop", "restart"} {
		if _, err := m.run(verb); err == nil || !strings.Contains(err.Error(), "no schtasks") {
			t.Errorf("%s: err = %v", verb, err)
		}
	}
}
