package conptyhost

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jbuffin/admiral/internal/childproc"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Command is what a pane runs. Env is the whole environment: nothing is added from the host's own.
type Command struct {
	Argv []string
	Dir  string
	Env  map[string]string
	Size sessionhost.Size
}

// Process is one pane's program and everything it starts; Write puts bytes into its input,
// and reports os.ErrClosed once the program takes no more.
type Process interface {
	io.Writer
	// Read gives what the pane printed. It may still have output to give after Wait has returned.
	io.Reader
	PID() int
	Resize(sessionhost.Size) error
	// Stop asks the tree to end and Kill ends it.
	Stop() error
	Kill() error
	// Wait is called once; it returns when the program has ended and nothing it started is left.
	Wait() (status int, signal string)
}

// Spawner starts a pane's program.
type Spawner func(Command) (Process, error)

type plain struct {
	cmd   *exec.Cmd
	tree  *childproc.Tree
	stdin io.WriteCloser
	// output is closed by the read that finds its end.
	output *os.File
}

// spawnPlain runs a program with pipes for input and output. It has no terminal, so on Windows it serves tests only.
func spawnPlain(c Command) (Process, error) {
	if len(c.Argv) == 0 {
		return nil, errors.New("sessionhost: a pane needs a command")
	}
	program, err := resolve(c.Argv[0], c.Env["PATH"])
	if err != nil {
		return nil, err
	}
	// Never nil, which would hand the program the host's environment.
	env := []string{}
	for k, v := range c.Env {
		env = append(env, k+"="+v)
	}
	cmd := exec.Command(program)
	cmd.Args, cmd.Dir, cmd.Env = c.Argv, c.Dir, env
	tree := childproc.New(cmd, childproc.NewProcessGroup())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// One pipe of the host's own, not cmd's: Wait would close cmd's before the last output is read.
	output, printed, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = printed, printed
	err = tree.Start()
	_ = printed.Close()
	if err != nil {
		_ = stdin.Close()
		_ = output.Close()
		return nil, fmt.Errorf("sessionhost: the pane's program did not start: %w", err)
	}
	return &plain{cmd, tree, stdin, output}, nil
}

// resolve looks a bare name up on the pane's PATH; exec.Command would use the host's.
func resolve(name, path string) (string, error) {
	if strings.ContainsRune(name, '/') || strings.ContainsRune(name, filepath.Separator) {
		return name, nil
	}
	for _, dir := range filepath.SplitList(path) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if found, ok := childproc.Executable(filepath.Join(dir, name)); ok {
			return found, nil
		}
	}
	return "", fmt.Errorf("sessionhost: %q is not on the pane's PATH", name)
}

func (p *plain) Write(b []byte) (int, error) {
	n, err := p.stdin.Write(b)
	if closedByProgram(err) {
		err = fmt.Errorf("%w: %w", os.ErrClosed, err)
	}
	return n, err
}

func (p *plain) Read(b []byte) (int, error) {
	n, err := p.output.Read(b)
	if err != nil {
		_ = p.output.Close()
	}
	return n, err
}

func (p *plain) PID() int { return p.cmd.Process.Pid }

// Resize does nothing: a pipe has no size.
func (p *plain) Resize(sessionhost.Size) error { return nil }

func (p *plain) Stop() error { return p.tree.Stop() }

func (p *plain) Kill() error { return p.tree.Kill() }

func (p *plain) Wait() (int, string) {
	_ = p.cmd.Wait()
	_ = p.tree.Kill()
	_ = p.tree.Close()
	state := p.cmd.ProcessState
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 0, sessionhost.SignalName(int(status.Signal()))
	}
	return state.ExitCode(), ""
}
