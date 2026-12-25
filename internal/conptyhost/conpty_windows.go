package conptyhost

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/jbuffin/admiral/internal/conpty"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

var setConsoleCtrlHandler = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")

// NewConPTY is a host whose panes run their programs on pseudoconsoles.
func NewConPTY(version string) *Host {
	// A host in a process group of its own starts with Ctrl+C off, and its panes would inherit that.
	_, _, _ = setConsoleCtrlHandler.Call(0, 0)
	h := New(version)
	h.spawn = spawnConPTY
	return h
}

// opening is what a pseudoconsole prints before its program does. It asks for win32 input and focus
// reports for itself, which no pane and no viewer of one asked for.
var opening = []byte("\x1b[?9001h\x1b[?1004h")

type pseudoconsole struct {
	*conpty.Pane
	opened bool
	// held is output read and not yet given.
	held []byte
}

func spawnConPTY(c Command) (Process, error) {
	if len(c.Argv) == 0 {
		return nil, errors.New("sessionhost: a pane needs a command")
	}
	program, err := findProgram(c.Argv[0], c.Dir, c.Env)
	if err != nil {
		return nil, err
	}
	// All the program gets: conpty reads a missing Env as empty, not as the host's.
	env := []string{}
	for _, k := range slices.Sorted(maps.Keys(c.Env)) {
		env = append(env, k+"="+c.Env[k])
	}
	pane, err := conpty.Start(conpty.Config{Path: program, Args: c.Argv, Dir: c.Dir, Env: env, Cols: c.Size.Cols, Rows: c.Size.Rows})
	if err != nil {
		return nil, err
	}
	return &pseudoconsole{Pane: pane}, nil
}

// findProgram looks a program up with the pane's PATH and PATHEXT, not the host's.
func findProgram(name, dir string, env map[string]string) (string, error) {
	extensions, _ := lookup(env, "PATHEXT", true)
	if extensions == "" {
		extensions = ".COM;.EXE;.BAT;.CMD"
	}
	// The first of the name's spellings that is a file, batch files too, which Start refuses by name.
	found := func(path string) (string, bool) {
		var spellings []string
		if filepath.Ext(path) != "" {
			spellings = append(spellings, path)
		}
		for _, ext := range strings.Split(extensions, ";") {
			if ext != "" {
				spellings = append(spellings, path+ext)
			}
		}
		for _, spelling := range spellings {
			if info, err := os.Stat(spelling); err == nil && !info.IsDir() {
				return spelling, true
			}
		}
		return "", false
	}
	if strings.ContainsAny(name, `\/:`) {
		path := name
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		path, err := filepath.Abs(path)
		if err != nil {
			return "", fmt.Errorf("sessionhost: %q: %w", name, err)
		}
		if program, ok := found(path); ok {
			return program, nil
		}
		// Start says why it cannot be run.
		return path, nil
	}
	path, _ := lookup(env, "PATH", true)
	for _, folder := range filepath.SplitList(path) {
		if !filepath.IsAbs(folder) {
			continue
		}
		if program, ok := found(filepath.Join(folder, name)); ok {
			return program, nil
		}
	}
	return "", fmt.Errorf("sessionhost: %q is not on the pane's PATH", name)
}

func (p *pseudoconsole) Read(b []byte) (int, error) {
	var failed error
	// Held until it is known whether the output begins with the pseudoconsole's opening.
	for !p.opened && failed == nil {
		n, err := p.Pane.Read(b)
		p.held, failed = append(p.held, b[:n]...), err
		if len(p.held) >= len(opening) || !bytes.HasPrefix(opening, p.held) {
			p.held, p.opened = bytes.TrimPrefix(p.held, opening), true
		}
	}
	if len(p.held) > 0 {
		n := copy(b, p.held)
		p.held = p.held[n:]
		if len(p.held) > 0 {
			return n, nil
		}
		return n, failed
	}
	if failed != nil {
		return 0, failed
	}
	return p.Pane.Read(b)
}

func (p *pseudoconsole) Resize(size sessionhost.Size) error {
	return p.Pane.Resize(size.Cols, size.Rows)
}

func (p *pseudoconsole) repaints() {}

// Wait reports no signal: Windows has none.
func (p *pseudoconsole) Wait() (int, string) { return p.Pane.Wait(), "" }
