package sessionhost

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

var errClosed = fmt.Errorf("control connection closed")

// tmuxClient is a tmux control client. Its callbacks and notifications run on one goroutine in the order tmux sent them, so a
// callback that ends a join snapshot and the %output after it are told apart. Neither may block.
type tmuxClient struct {
	cmd *exec.Cmd

	mu      sync.Mutex
	stdin   io.WriteCloser
	pending []func(reply)
	closed  bool

	done chan struct{}
}

// target must be exact ("=name:"): tmux resolves a bare name to any session it prefixes.
func attachControl(tmux, sock, target string, notify func(line string), flags ...string) (*tmuxClient, error) {
	// -N: attaching to a dead socket would start a server.
	args := append([]string{"-N", "-f", "/dev/null", "-S", sock, "-u", "-C", "attach-session"}, flags...)
	cmd := exec.Command(tmux, append(args, "-t", target)...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMUX=") && !strings.HasPrefix(kv, "TMUX_PANE=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &tmuxClient{cmd: cmd, stdin: stdin, done: make(chan struct{})}
	p := &parser{notify: notify, onReply: c.reply}
	go func() {
		_ = p.run(stdout)
		c.fail()
		_ = cmd.Wait()
		close(c.done)
	}()
	return c, nil
}

func (c *tmuxClient) reply(r reply) {
	c.mu.Lock()
	var f func(reply)
	if len(c.pending) > 0 {
		f, c.pending = c.pending[0], c.pending[1:]
	}
	c.mu.Unlock()
	if f != nil {
		f(r)
	}
}

func (c *tmuxClient) fail() {
	c.mu.Lock()
	c.closed = true
	pending := c.pending
	c.pending = nil
	c.mu.Unlock()
	for _, f := range pending {
		f(reply{err: errClosed})
	}
}

// Do sends the commands in one write, so no other command comes between them. done runs
// on the reader goroutine, or at once with every error set if the client is closed.
func (c *tmuxClient) Do(batch tmuxBatch, done func(out [][]string, errs []error)) {
	lines := batch.lines
	out := make([][]string, len(lines))
	errs := make([]error, len(lines))
	entries := make([]func(reply), len(lines))
	for i := range lines {
		entries[i] = func(r reply) {
			out[i], errs[i] = r.lines, r.err
			if i == len(lines)-1 && done != nil {
				done(out, errs)
			}
		}
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		if done != nil {
			for i := range errs {
				errs[i] = errClosed
			}
			done(out, errs)
		}
		return
	}
	c.pending = append(c.pending, entries...)
	_, err := io.WriteString(c.stdin, strings.Join(lines, "\n")+"\n")
	c.mu.Unlock()
	if err != nil {
		_ = c.stdin.Close()
	}
}

// Close detaches: tmux ends the client when its input ends.
func (c *tmuxClient) Close() {
	c.mu.Lock()
	_ = c.stdin.Close()
	c.mu.Unlock()
}

func (c *tmuxClient) Done() <-chan struct{} { return c.done }
