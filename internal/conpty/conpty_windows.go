// Adapted from charmbracelet/x/conpty and Go's os/exec and syscall packages; their licenses are beside this file.

package conpty

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Config is what a pane runs.
type Config struct {
	// Path is absolute: nothing is looked up on a PATH.
	Path string
	// Args is the whole argument list, the program's name first.
	Args []string
	Dir  string
	// Env is the whole environment.
	Env        []string
	Cols, Rows int
}

// Pane is one program on a pseudoconsole and everything it starts.
type Pane struct {
	in, out *os.File
	process windows.Handle
	pid     int
	started time.Time
	// port hears from the job; only Wait and a failed Start use it.
	port  windows.Handle
	ended atomic.Bool

	// mu guards the fields below; a handle is 0 once closed, and a closed one must not reach Windows again.
	mu      sync.Mutex
	console windows.Handle
	job     windows.Handle
	// killed are processes Kill ended, which may leave the job before they have finished exiting.
	killed []windows.Handle
}

const attributeJobList = 0x0002000D // PROC_THREAD_ATTRIBUTE_JOB_LIST, which x/sys lacks.

// Only from Windows build 26100, and x/sys lacks it.
var releasePseudoConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReleasePseudoConsole")

func commandLine(args []string) string { return windows.ComposeCommandLine(args) }

// LineLength is how long a program started with args has its command line, in UTF-16 units.
func LineLength(args []string) int { return len(utf16.Encode([]rune(commandLine(args)))) }

// Start starts the program in a pseudoconsole and a kill-on-close job of its own.
func Start(c Config) (_ *Pane, err error) {
	if !filepath.IsAbs(c.Path) {
		return nil, fmt.Errorf("conpty: %q is not an absolute path", c.Path)
	}
	// Windows drops trailing dots and spaces, and runs a batch file through cmd.exe, which quotes differently.
	// What follows a colon names a stream of the same file.
	file, _, _ := strings.Cut(c.Path[len(filepath.VolumeName(c.Path)):], ":")
	if name := strings.ToLower(strings.TrimRight(file, ". ")); strings.HasSuffix(name, ".cmd") || strings.HasSuffix(name, ".bat") {
		return nil, fmt.Errorf("conpty: %s is a batch file: cmd.exe could run its arguments as commands", c.Path)
	}
	if err := releasePseudoConsole.Find(); err != nil {
		return nil, fmt.Errorf("conpty: Windows before build 26100: %w", err)
	}
	path, err := windows.UTF16PtrFromString(c.Path)
	if err != nil {
		return nil, fmt.Errorf("conpty: path: %w", err)
	}
	line, err := windows.UTF16PtrFromString(commandLine(c.Args))
	if err != nil {
		return nil, fmt.Errorf("conpty: arguments: %w", err)
	}
	var dir *uint16
	if c.Dir != "" {
		if dir, err = windows.UTF16PtrFromString(c.Dir); err != nil {
			return nil, fmt.Errorf("conpty: folder: %w", err)
		}
	}
	env, err := environmentBlock(c.Env)
	if err != nil {
		return nil, fmt.Errorf("conpty: environment: %w", err)
	}

	// No pipe end is inheritable, so no other child can hold a pane's output open.
	var consoleIn, input, output, consoleOut windows.Handle
	if err := windows.CreatePipe(&consoleIn, &input, nil, 0); err != nil {
		return nil, fmt.Errorf("conpty: input pipe: %w", err)
	}
	p := &Pane{in: os.NewFile(uintptr(input), "conpty-input")}
	// The pseudoconsole has its own copies of its ends; ours would keep the output from ending.
	defer windows.CloseHandle(consoleIn)
	defer func() {
		if err != nil {
			p.abandon()
		}
	}()
	if err := windows.CreatePipe(&output, &consoleOut, nil, 0); err != nil {
		return nil, fmt.Errorf("conpty: output pipe: %w", err)
	}
	p.out = os.NewFile(uintptr(output), "conpty-output")
	defer windows.CloseHandle(consoleOut)

	size := windows.Coord{X: int16(c.Cols), Y: int16(c.Rows)}
	if err := windows.CreatePseudoConsole(size, consoleIn, consoleOut, 0, &p.console); err != nil {
		return nil, fmt.Errorf("conpty: create pseudoconsole: %w", err)
	}
	if p.job, p.port, err = killOnCloseJob(); err != nil {
		return nil, err
	}

	attributes, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		return nil, fmt.Errorf("conpty: attribute list: %w", err)
	}
	defer attributes.Delete()
	// This attribute's value is the handle itself, not a pointer to it.
	if err := attributes.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		*(*unsafe.Pointer)(unsafe.Pointer(&p.console)), unsafe.Sizeof(p.console)); err != nil {
		return nil, fmt.Errorf("conpty: pseudoconsole attribute: %w", err)
	}
	// In the job from its creation, so the program can't start anything outside it.
	jobs := [1]windows.Handle{p.job}
	if err := attributes.Update(attributeJobList, unsafe.Pointer(&jobs), unsafe.Sizeof(jobs)); err != nil {
		return nil, fmt.Errorf("conpty: job attribute: %w", err)
	}

	startup := windows.StartupInfoEx{ProcThreadAttributeList: attributes.List()}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	// With no handles named, or the program would take the host's redirected ones over the pseudoconsole's.
	startup.Flags = windows.STARTF_USESTDHANDLES
	var info windows.ProcessInformation
	if err := windows.CreateProcess(path, line, nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT|windows.EXTENDED_STARTUPINFO_PRESENT,
		&env[0], dir, &startup.StartupInfo, &info); err != nil {
		return nil, fmt.Errorf("conpty: start %s: %w", c.Path, err)
	}
	_ = windows.CloseHandle(info.Thread)
	p.process, p.pid = info.Process, int(info.ProcessId)
	// Read now: Wait closes the handle.
	var created, ended, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(p.process, &created, &ended, &kernel, &user); err != nil {
		return nil, fmt.Errorf("conpty: the program's creation time: %w", err)
	}
	p.started = time.Unix(0, created.Nanoseconds())
	// Released, the pseudoconsole exits by itself once its last program has gone, which ends the output.
	if hresult, _, _ := releasePseudoConsole.Call(uintptr(p.console)); uint32(hresult) != 0 {
		return nil, fmt.Errorf("conpty: release pseudoconsole: %w", windows.Errno(uint32(hresult)))
	}
	return p, nil
}

// abandon ends and closes what a failed Start had made. The output goes first, so the close of the
// pseudoconsole has nothing to wait for.
func (p *Pane) abandon() {
	_ = p.in.Close()
	if p.out != nil {
		_ = p.out.Close()
	}
	if p.process != 0 {
		emptyJob(p.job, p.port)
		_ = windows.CloseHandle(p.process)
	}
	if p.console != 0 {
		windows.ClosePseudoConsole(p.console)
	}
	if p.job != 0 {
		_ = windows.CloseHandle(p.job)
		_ = windows.CloseHandle(p.port)
	}
}

// Adapted from dedupEnvCase in Go's os/exec and createEnvBlock in its syscall package.
func environmentBlock(env []string) ([]uint16, error) {
	// An empty entry would end the block early, and of names equal ignoring case the last one counts.
	var kept []string
	seen := map[string]bool{}
	for _, s := range slices.Backward(env) {
		if strings.ContainsRune(s, 0) {
			return nil, errors.New("an entry holds a NUL")
		}
		if s == "" {
			continue
		}
		i := strings.Index(s, "=")
		if i == 0 { // a name such as =C: starts with the sign
			i = strings.Index(s[1:], "=") + 1
		}
		if i >= 0 {
			name := strings.ToLower(s[:i])
			if seen[name] {
				continue
			}
			seen[name] = true
		}
		kept = append(kept, s)
	}
	slices.Reverse(kept)
	// Windows asks for a block sorted by name, ignoring case.
	slices.SortStableFunc(kept, func(a, b string) int {
		nameA, _, _ := strings.Cut(a, "=")
		nameB, _, _ := strings.Cut(b, "=")
		return strings.Compare(strings.ToUpper(nameA), strings.ToUpper(nameB))
	})
	var block []uint16
	for _, s := range kept {
		for _, r := range s {
			block = utf16.AppendRune(block, r)
		}
		block = append(block, 0)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}

// Read gives what the pane printed, and an error once the program has ended and all of it was read.
// The caller reads to that error, also after Kill, or the pane's handles leak.
func (p *Pane) Read(b []byte) (int, error) {
	n, err := p.out.Read(b)
	if err != nil {
		p.closeConsole()
		_ = p.out.Close()
		_ = p.in.Close()
	}
	return n, err
}

// Write puts bytes into the program's input, and reports os.ErrClosed once it takes no more.
func (p *Pane) Write(b []byte) (int, error) {
	if p.ended.Load() {
		return 0, os.ErrClosed
	}
	n, err := p.in.Write(b)
	if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA) {
		err = fmt.Errorf("%w: %w", os.ErrClosed, err)
	}
	return n, err
}

// PID is the program's process id.
func (p *Pane) PID() int { return p.pid }

// Started is when Windows made the program's process, which with PID names it and no later one.
func (p *Pane) Started() time.Time { return p.started }

// Resize sets the pseudoconsole's size.
func (p *Pane) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.console == 0 {
		return os.ErrClosed
	}
	return windows.ResizePseudoConsole(p.console, windows.Coord{X: int16(cols), Y: int16(rows)})
}

// Stop closes the pseudoconsole, which asks the program to end.
func (p *Pane) Stop() error {
	p.closeConsole()
	return nil
}

// closeConsole does not wait, so Stop returns whether or not anyone reads.
func (p *Pane) closeConsole() {
	p.mu.Lock()
	console := p.console
	p.console = 0
	p.mu.Unlock()
	if console != 0 {
		go windows.ClosePseudoConsole(console)
	}
}

// Kill ends the job: the program and everything it started.
func (p *Pane) Kill() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.job == 0 {
		return nil
	}
	running := openProcesses(p.job)
	if err := windows.TerminateJobObject(p.job, 1); err != nil {
		for _, process := range running {
			_ = windows.CloseHandle(process)
		}
		return err
	}
	p.killed = append(p.killed, running...)
	return nil
}

// Wait is called once; it ends whatever the program left, and returns its exit status when nothing is left.
func (p *Pane) Wait() int {
	// Neither call can fail on a process handle that only Wait closes.
	_, _ = windows.WaitForSingleObject(p.process, windows.INFINITE)
	var status uint32
	_ = windows.GetExitCodeProcess(p.process, &status)
	p.ended.Store(true)
	// Without mu, so Kill and Stop never wait for this; only Wait closes the job.
	emptyJob(p.job, p.port)
	p.mu.Lock()
	_ = windows.CloseHandle(p.job)
	p.job = 0
	killed := p.killed
	p.killed = nil
	p.mu.Unlock()
	for _, process := range killed {
		_, _ = windows.WaitForSingleObject(process, windows.INFINITE)
		_ = windows.CloseHandle(process)
	}
	_ = windows.CloseHandle(p.port)
	_ = windows.CloseHandle(p.process)
	return int(status)
}
