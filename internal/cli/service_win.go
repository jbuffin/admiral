package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/winservice"
)

// startWait bounds how long Task Scheduler has to bring admiralw up, looked for every startPoll.
const (
	startWait = 10 * time.Second
	startPoll = 100 * time.Millisecond
)

// stopWait outlasts the server's own limit on a drain.
const stopWait = 15 * time.Second

// Tests replace these: schtasks, the process table and who is asking.
var (
	winSchtasks                         = runSchtasks
	winProcesses   winservice.Processes = winservice.System{}
	winSID                              = winservice.CurrentSID
	winElevated                         = winservice.Elevated
	winExecutable                       = os.Executable
	winNow                              = time.Now
	winSleep                            = time.Sleep
	winReplaceable                      = home.Replaceable
)

// runSchtasks answers the exit code; err is only for a schtasks that didn't run.
func runSchtasks(args ...string) (int, string, error) {
	cmd := exec.Command(winservice.SchtasksPath(), args...)
	cmd.Env = childenv.Base()
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(out), nil
	}
	return 0, string(out), err
}

// schtasks runs a call that has to succeed.
func schtasks(args ...string) error {
	code, out, err := winSchtasks(args...)
	if err != nil {
		return fmt.Errorf("schtasks %s: %w", args[0], err)
	}
	if code != 0 {
		return fmt.Errorf("schtasks %s: exit %d: %s", args[0], code, strings.TrimSpace(out))
	}
	return nil
}

// winTask is a registered task and whose it is.
type winTask struct{ name, sid string }

// tasksOf lists sid's registered tasks, under either name.
func tasksOf(sid string) ([]winTask, error) {
	var found []winTask
	for _, name := range []string{winservice.Name(sid), winservice.RootName(sid)} {
		code, _, err := winSchtasks("/Query", "/TN", name)
		if err != nil {
			return nil, fmt.Errorf("schtasks /Query: %w", err)
		}
		if code == 0 {
			found = append(found, winTask{name, sid})
		}
	}
	if len(found) == 0 {
		// The exit code doesn't say a missing task from a scheduler that can't answer.
		if err := schtasks("/Query", "/FO", "CSV", "/NH"); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// definition reads a registered task back.
func definition(name string) (winservice.Definition, error) {
	code, out, err := winSchtasks("/Query", "/TN", name, "/XML")
	if err == nil && code != 0 {
		err = fmt.Errorf("exit %d: %s", code, strings.TrimSpace(out))
	}
	if err != nil {
		return winservice.Definition{}, fmt.Errorf("schtasks /Query %s: %w", name, err)
	}
	d, err := winservice.ReadDefinition(out)
	if err != nil {
		return d, fmt.Errorf("read the task %s: %w", name, err)
	}
	return d, nil
}

// controlled is the task start, stop and restart act on.
func controlled(verb string) (winTask, error) {
	task, err := chosen(verb)
	if err != nil || !winElevated() {
		return task, err
	}
	// Administrator rights must not start, or end, more than the user the task is named for could.
	d, err := definition(task.name)
	if err != nil {
		return winTask{}, err
	}
	if !d.RunsOnlyAs(task.sid) {
		return winTask{}, fmt.Errorf("the task %s doesn't run as the user it is named for without administrator rights, so it was left alone", task.name)
	}
	return task, nil
}

func chosen(verb string) (winTask, error) {
	sid, err := winSID()
	if err != nil {
		return winTask{}, err
	}
	own, err := tasksOf(sid)
	if err != nil {
		return winTask{}, err
	}
	if len(own) > 0 {
		return own[0], nil
	}
	if !winElevated() {
		return winTask{}, errors.New("the service is not installed; run: admiral service install")
	}
	// An elevated prompt may be another account's, so take the one Admiral task there is.
	_, out, err := winSchtasks("/Query", "/TN", winservice.Folder, "/FO", "CSV", "/NH")
	if err != nil {
		return winTask{}, fmt.Errorf("schtasks /Query: %w", err)
	}
	// Only the names are read: the other columns are in Windows' language.
	var names []string
	for _, line := range strings.Split(out, "\n") {
		name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), `"`), `"`)
		if strings.HasPrefix(name, winservice.Folder+"S-1-") && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) != 1 {
		return winTask{}, fmt.Errorf("can't tell whose service this is; run admiral service %s in a normal terminal, not as administrator", verb)
	}
	return winTask{names[0], strings.TrimPrefix(names[0], winservice.Folder)}, nil
}

func windowsService(verb string, std IO) error {
	switch verb {
	case "install":
		return windowsInstall(std)
	case "uninstall":
		return windowsUninstall(std)
	case "status":
		return windowsStatus(std)
	}
	task, err := controlled(verb)
	if err != nil {
		return err
	}
	if verb != "start" {
		if _, stopped, err := windowsStop(task.sid, []winTask{task}, std); err != nil {
			if stopped && verb == "restart" {
				err = leftStopped(err, "admiral service start")
			}
			return err
		}
	}
	if verb != "stop" {
		if err := runTask(task, func() (string, error) { return taskHome(task) }); err != nil {
			return err
		}
	}
	fmt.Fprintf(std.Out, "Admiral: %s done.\n", verb)
	return nil
}

// leftStopped is a failure after Admiral was stopped, which has to say so.
func leftStopped(err error, again string) error {
	return fmt.Errorf("%w. Admiral's service is stopped; start it with: %s", err, again)
}

// runTask runs the task, which a running one ignores, and waits for its admiralw: schtasks answers before that.
func runTask(task winTask, home func() (string, error)) error {
	if err := schtasks("/Run", "/TN", task.name); err != nil {
		return err
	}
	for end := winNow().Add(startWait); ; winSleep(startPoll) {
		supervisors, err := winProcesses.Supervisors(task.sid, max(0, end.Sub(winNow())))
		if err != nil {
			return fmt.Errorf("find admiralw: %w. Admiral may not be running; start it with: admiral service start", err)
		}
		for _, p := range supervisors {
			p.Close()
		}
		if len(supervisors) > 0 {
			return nil
		}
		if !winNow().Before(end) {
			break
		}
	}
	err := fmt.Errorf("admiralw didn't start within %s", startWait)
	dir, homeErr := home()
	if homeErr != nil {
		return errors.Join(err, homeErr)
	}
	return fmt.Errorf("%w. See %s, under Admiral's data folder %s", err, filepath.Join(dir, "logs", "admiral.log"), dir)
}

// taskHome is the data folder the task's admiralw uses, which the caller's ADMIRAL_HOME says nothing about.
func taskHome(task winTask) (string, error) {
	d, err := definition(task.name)
	if err != nil {
		return "", err
	}
	if dir := d.Home(); dir != "" {
		return dir, nil
	}
	sid, err := winSID()
	if err != nil {
		return "", err
	}
	if task.sid != sid {
		return `%USERPROFILE%\.admiral of that account`, nil
	}
	user, err := os.UserHomeDir()
	return filepath.Join(user, ".admiral"), err
}

// windowsStop ends sid's tasks, which kills only admiralw, and waits for the server that leaves to drain. It also
// ends what is running with no task or no admiralw. running says whether an admiralw was, stopped whether a
// failure left the service stopped: the tasks ended, no admiralw left and no server known to run.
func windowsStop(sid string, tasks []winTask, std IO) (running, stopped bool, err error) {
	supervisors, err := winProcesses.Supervisors(sid, stopWait)
	if err != nil {
		return false, false, fmt.Errorf("find admiralw: %w", err)
	}
	var servers []winservice.Proc
	defer func() {
		for _, p := range append(supervisors, servers...) {
			p.Close()
		}
	}()
	running = len(supervisors) > 0
	for _, t := range tasks {
		if err := schtasks("/End", "/TN", t.name); err != nil {
			return running, false, err
		}
	}
	// One started by hand, or left by a deleted task, outlives this.
	for _, s := range supervisors {
		terminated, err := waitOrKill(s)
		if err != nil {
			return running, false, fmt.Errorf("could not terminate admiralw (process %d): %w", s.PID(), err)
		}
		if terminated {
			fmt.Fprintf(std.Out, "admiralw didn't stop within %s, so it was terminated.\n", stopWait)
		}
	}
	// Looked for once no admiralw is left to start another.
	if servers, err = winProcesses.Servers(sid, stopWait); err != nil {
		return running, true, fmt.Errorf("find Admiral's server: %w", err)
	}
	for _, s := range servers {
		terminated, err := waitOrKill(s)
		if err != nil {
			return running, false, fmt.Errorf("could not terminate Admiral's server (process %d): %w", s.PID(), err)
		}
		if terminated {
			fmt.Fprintf(std.Out, "Admiral's server didn't stop within %s, so it was terminated.\n", stopWait)
		}
	}
	return running, true, nil
}

func waitOrKill(p winservice.Proc) (terminated bool, err error) {
	if p.Wait(stopWait) {
		return false, nil
	}
	killErr := p.Kill()
	if !p.Wait(stopWait) {
		return false, errors.Join(errors.New("it is still running"), killErr)
	}
	return true, nil
}

// admiralwBeside is the supervisor installed with the running admiral.exe.
func admiralwBeside(home string) (string, error) {
	exe, err := winExecutable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	// By folder: admiral.exe in the home's bin is a hard link to the installed one, so the files can't tell them apart.
	bin := filepath.Dir(launcher.AdmiralBinary("windows", home))
	if same, _ := pathid.Same(filepath.Dir(exe), bin); same {
		return "", fmt.Errorf("%s is Admiral's own copy; run the installed admiral.exe to install the service", exe)
	}
	admiralw := filepath.Join(filepath.Dir(exe), "admiralw.exe")
	if _, err := os.Stat(admiralw); err != nil {
		return "", fmt.Errorf("admiralw.exe is not beside %s: %w", exe, err)
	}
	return admiralw, nil
}

// warnReplaceable says so when what the task will run at every logon isn't the user's alone.
func warnReplaceable(admiralw string, std IO) {
	found, err := winReplaceable(admiralw, filepath.Join(filepath.Dir(admiralw), "admiral.exe"))
	if err != nil {
		fmt.Fprintf(std.Err, "warning: couldn't check who may replace %s: %v\n", admiralw, err)
	}
	for _, path := range found {
		fmt.Fprintf(std.Err, "warning: another account can change %s, and so what Admiral runs as you at logon; remove that access or install Admiral in your user profile.\n", path)
	}
}

func windowsInstall(std IO) error {
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	logDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return err
	}
	admiralw, err := admiralwBeside(dir)
	if err != nil {
		return err
	}
	warnReplaceable(admiralw, std)
	sid, err := winSID()
	if err != nil {
		return err
	}
	task := winservice.Task{SID: sid, Program: admiralw, Home: os.Getenv("ADMIRAL_HOME")}
	if task.Home != "" {
		if task.Home, err = filepath.Abs(task.Home); err != nil {
			return err
		}
	}
	file := filepath.Join(logDir, "task.xml")
	if err := os.WriteFile(file, task.XML(), 0o600); err != nil {
		return err
	}
	defer os.Remove(file)
	old, err := tasksOf(sid)
	if err != nil {
		return err
	}
	// A running task keeps the old admiralw until it is ended.
	running, stopped, err := windowsStop(sid, old, std)
	if err != nil {
		switch {
		case stopped && len(old) > 0:
			err = leftStopped(err, "admiral service start")
		case stopped && running:
			// No task to start: only installing makes one.
			err = leftStopped(err, "admiral service install")
		}
		return err
	}
	name := winservice.Name(sid)
	if err := schtasks("/Create", "/TN", name, "/XML", file, "/F"); err != nil {
		// Some accounts may not create a folder.
		root := winservice.RootName(sid)
		if schtasks("/Create", "/TN", root, "/XML", file, "/F") != nil {
			// The service that worked before this was run goes on working.
			if running && len(old) > 0 {
				err = errors.Join(err, schtasks("/Run", "/TN", old[0].name))
			}
			return err
		}
		name = root
	}
	for _, t := range old {
		if t.name != name {
			if err := schtasks("/Delete", "/TN", t.name, "/F"); err != nil {
				return err
			}
		}
	}
	if err := runTask(winTask{name, sid}, func() (string, error) { return dir, nil }); err != nil {
		return err
	}
	fmt.Fprintf(std.Out, "Admiral will start at logon and restart if it crashes. Logs: %s\n", filepath.Join(logDir, "admiral.log"))
	return printURL(std)
}

func windowsUninstall(std IO) error {
	sid, err := winSID()
	if err != nil {
		return err
	}
	tasks, err := tasksOf(sid)
	if err != nil {
		return err
	}
	if _, _, err := windowsStop(sid, tasks, std); err != nil {
		return err
	}
	for _, t := range tasks {
		if err := schtasks("/Delete", "/TN", t.name, "/F"); err != nil {
			return err
		}
	}
	fmt.Fprintln(std.Out, "Admiral will no longer start at logon.")
	return nil
}

func windowsStatus(std IO) error {
	sid, err := winSID()
	if err != nil {
		return err
	}
	tasks, err := tasksOf(sid)
	if err != nil {
		return err
	}
	if len(tasks) == 0 {
		fmt.Fprintln(std.Out, "Service: not installed")
		return nil
	}
	// The task's own state is in Windows' language, and stays Ready while a server it left behind runs.
	supervisors, err := winProcesses.Supervisors(sid, stopWait)
	if err != nil {
		return fmt.Errorf("find admiralw: %w", err)
	}
	for _, p := range supervisors {
		p.Close()
	}
	if len(supervisors) > 0 {
		fmt.Fprintln(std.Out, "Service: installed, running")
	} else {
		fmt.Fprintln(std.Out, "Service: installed, not running")
	}
	return printURL(std)
}
