// Shared helpers: watch a process tree through a pipe every member inherits, with no polling.
package childproc_test

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// testCtx ends shortly before the test binary's own deadline, so a hang fails and cleans up.
func testCtx(t *testing.T) context.Context {
	t.Helper()
	deadline, ok := t.Deadline()
	if !ok {
		return context.Background()
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline.Add(-5*time.Second))
	t.Cleanup(cancel)
	return ctx
}

// Every process holds these pipes as stdin and stderr: a line proves one runs, EOF that none does.
type tree struct {
	t       *testing.T
	pidFile string
	in      *os.File // write to it to talk to the grandchild
	lines   chan string
	childIn *os.File // our copy of the ends the processes inherit
	childUp *os.File
}

func newTree(t *testing.T, cmd *exec.Cmd) *tree {
	t.Helper()
	inR, inW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &tree{t: t, pidFile: filepath.Join(t.TempDir(), "pid"), in: inW, lines: make(chan string, 32), childIn: inR, childUp: outW}
	cmd.Stdin, cmd.Stderr = inR, outW
	cmd.Env = append(cmd.Environ(), "PIDFILE="+p.pidFile)
	read := make(chan struct{})
	go func() {
		defer close(read)
		defer close(p.lines)
		s := bufio.NewScanner(outR)
		for s.Scan() {
			p.lines <- strings.TrimSpace(s.Text())
		}
	}()
	// Registered first, so it runs last: kill by pid without the code under test.
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		p.closeChildEnds()
		if pid := p.recordedPid(); pid > 0 {
			select {
			case _, open := <-p.lines:
				if !open {
					pid = 0 // every holder is gone, so the pid may be anyone's now
				}
			default:
			}
			if pid > 0 {
				if proc, err := os.FindProcess(pid); err == nil {
					_ = proc.Kill()
				}
			}
		}
		_ = inW.Close()
		_ = outR.Close()
		<-read
	})
	return p
}

// closeChildEnds drops our copies once the command has started, or EOF would never come.
func (p *tree) closeChildEnds() {
	_ = p.childIn.Close()
	_ = p.childUp.Close()
}

func (p *tree) recordedPid() int {
	b, _ := os.ReadFile(p.pidFile)
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

// expect reads one line from each of the named processes, in any order.
func (p *tree) expect(want ...string) {
	p.t.Helper()
	left := map[string]int{}
	for _, w := range want {
		left[w]++
	}
	ctx := testCtx(p.t)
	for range want {
		select {
		case line, open := <-p.lines:
			if !open {
				p.t.Fatalf("every process ended while waiting for %q", want)
			}
			if left[line] == 0 {
				p.t.Fatalf("read %q, want one of %q", line, want)
			}
			left[line]--
		case <-ctx.Done():
			p.t.Fatalf("still waiting for %q", want)
		}
	}
}

// ready waits for the grandchild to say it is up, and returns the pid it recorded.
func (p *tree) ready() int {
	p.t.Helper()
	p.expect("ready")
	pid := p.recordedPid()
	if pid <= 0 {
		p.t.Fatalf("no grandchild pid in %s", p.pidFile)
	}
	return pid
}

// expectGone waits until no process of the tree is left.
func (p *tree) expectGone() {
	p.t.Helper()
	ctx := testCtx(p.t)
	for {
		select {
		case line, open := <-p.lines:
			if !open {
				return
			}
			p.t.Logf("ignored %q", line)
		case <-ctx.Done():
			p.t.Fatalf("a process of the tree is still running (grandchild pid %d)", p.recordedPid())
		}
	}
}

// expectAlive asks the grandchild to answer, which a killed one cannot.
func (p *tree) expectAlive() {
	p.t.Helper()
	if _, err := io.WriteString(p.in, "ping\n"); err != nil {
		p.t.Fatalf("no process left to ask: %v", err)
	}
	p.expect("pong")
}

// wait is cmd.Wait that fails the test instead of hanging it.
func wait(t *testing.T, cmd *exec.Cmd) error {
	t.Helper()
	return within(t, "Wait", cmd.Wait)
}

func within(t *testing.T, what string, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-testCtx(t).Done():
		t.Fatalf("%s never returned", what)
		return nil
	}
}
