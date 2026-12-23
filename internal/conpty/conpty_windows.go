// Adapted from charmbracelet/x/conpty and Go's syscall package; their licenses are beside this file.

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
	// released says the pseudoconsole exits by itself once its last program has gone.
	released bool
	ended    atomic.Bool

	// mu guards the two handles, each 0 once closed; a closed one must not reach Windows again.
	mu      sync.Mutex
	console windows.Handle
	job     windows.Handle
}

const attributeJobList = 0x0002000D // PROC_THREAD_ATTRIBUTE_JOB_LIST, which x/sys lacks.

// Only from Windows build 26100, and x/sys lacks it.
var releasePseudoConsole = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReleasePseudoConsole")

// Start starts the program in a pseudoconsole and a kill-on-close job of its own.
func Start(c Config) (_ *Pane, err error) {
	if !filepath.IsAbs(c.Path) {
		return nil, fmt.Errorf("conpty: %q is not an absolute path", c.Path)
	}
	path, err := windows.UTF16PtrFromString(c.Path)
	if err != nil {
		return nil, fmt.Errorf("conpty: path: %w", err)
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(c.Args))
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
	if p.job, err = killOnCloseJob(); err != nil {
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
	if releasePseudoConsole.Find() == nil {
		hresult, _, _ := releasePseudoConsole.Call(uintptr(p.console))
		p.released = hresult == 0
	}
	return p, nil
}

// abandon closes what a failed Start had opened. The output goes first: before build 26100,
// closing a pseudoconsole waits for its output to be read or closed.
func (p *Pane) abandon() {
	_ = p.in.Close()
	if p.out != nil {
		_ = p.out.Close()
	}
	if p.console != 0 {
		windows.ClosePseudoConsole(p.console)
	}
	if p.job != 0 {
		_ = windows.CloseHandle(p.job)
	}
}

func killOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("conpty: create job object: %w", err)
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(job)
		return 0, fmt.Errorf("conpty: set job object limits: %w", err)
	}
	return job, nil
}

// Adapted from createEnvBlock in Go's syscall package.
func environmentBlock(env []string) ([]uint16, error) {
	// Windows asks for a block sorted by name, ignoring case.
	sorted := slices.Clone(env)
	slices.SortStableFunc(sorted, func(a, b string) int {
		nameA, _, _ := strings.Cut(a, "=")
		nameB, _, _ := strings.Cut(b, "=")
		return strings.Compare(strings.ToUpper(nameA), strings.ToUpper(nameB))
	})
	var block []uint16
	for _, s := range sorted {
		if strings.ContainsRune(s, 0) {
			return nil, errors.New("an entry holds a NUL")
		}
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

// closeConsole does not wait: before build 26100 the close returns only once the output is read.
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
	return windows.TerminateJobObject(p.job, 1)
}

// Wait is called once; it returns the exit status when the program has ended, after ending whatever it left.
func (p *Pane) Wait() int {
	// Neither call can fail on a process handle that only Wait closes.
	_, _ = windows.WaitForSingleObject(p.process, windows.INFINITE)
	var status uint32
	_ = windows.GetExitCodeProcess(p.process, &status)
	p.ended.Store(true)
	_ = p.Kill()
	p.mu.Lock()
	_ = windows.CloseHandle(p.job)
	p.job = 0
	p.mu.Unlock()
	_ = windows.CloseHandle(p.process)
	// A released pseudoconsole ends the output by itself; closing it here could cut off what is unread.
	if !p.released {
		p.closeConsole()
	}
	return int(status)
}
