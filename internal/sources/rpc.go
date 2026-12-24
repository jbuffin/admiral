package sources

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/childproc"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/delay"
)

const (
	// maxLine is the longest line a plugin may send; a longer one is dropped.
	maxLine   = 16 << 20
	stopGrace = time.Second
)

var callTimeout = delay.From("ADMIRAL_CALL_TIMEOUT", 10*time.Second)

// runTimeout is a module action run's time to answer; a run waits on a person's upstream.
var runTimeout = delay.From("ADMIRAL_RUN_TIMEOUT", 60*time.Second)

var (
	errTimeout    = errors.New("the order source did not answer in time")
	errNotRunning = errors.New("the order source is not running")
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return cleanMsg(e.Message) }

type reply struct {
	result json.RawMessage
	err    *rpcError
}

type conn interface {
	call(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, error)
	stop()
	kill()
	exited() <-chan struct{}
	exitReason() string
}

// answerer is a conn that knows when a panel's orders were last answered, which may be before this pull: the built-in
// GitHub source's search runs on its own schedule. The zero time means it has not answered yet.
type answerer interface{ answeredAt(panel string) time.Time }

type proc struct {
	key    string
	tree   *childproc.Tree
	stdin  *os.File
	onNote func(method string, params json.RawMessage)

	wmu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan reply

	gone    chan struct{} // closed once the process is gone and its stdout drained
	exitErr error
}

func startProc(key string, m Manifest, dir string, env []string, onNote func(string, json.RawMessage)) (*proc, error) {
	exe, args, err := pluginCommand(computer.GOOS(), dir, m)
	if err != nil {
		return nil, fmt.Errorf("plugin %s: %w", m.Name, err)
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, err
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin, cmd.Stdout = inR, outW
	cmd.Stderr = &linePrefixer{prefix: "source " + key + ": ", out: os.Stderr}
	tree := childproc.New(cmd)
	cmd.WaitDelay = 2 * time.Second
	err = tree.Start()
	inR.Close()
	outW.Close()
	if err != nil {
		inW.Close()
		outR.Close()
		return nil, fmt.Errorf("plugin %s: start %s: %w", m.Name, exe, err)
	}
	p := &proc{key: key, tree: tree, stdin: inW, onNote: onNote, pending: map[int64]chan reply{}, gone: make(chan struct{})}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		p.read(outR)
		outR.Close()
	}()
	go func() {
		err := cmd.Wait()
		_ = tree.Kill() // whatever it left behind
		_ = tree.Close()
		<-drained
		p.mu.Lock()
		p.exitErr = err
		p.mu.Unlock()
		inW.Close()
		close(p.gone)
	}()
	return p, nil
}

// pluginCommand is what a plugin runs on goos: the executable and its arguments.
func pluginCommand(goos, dir string, m Manifest) (string, []string, error) {
	command, args := m.Command, m.Args
	if goos == "windows" {
		w, err := m.windowsBlock()
		if err != nil {
			return "", nil, err
		}
		if w != nil {
			command, args = w.Command, w.Args
		}
	}
	exe, err := resolveCommand(goos, dir, command)
	return exe, args, err
}

// resolveCommand finds the executable: a command that is a path is relative to
// the plugin's folder, a bare name is looked up by childenv.LookPath.
func resolveCommand(goos, dir, command string) (string, error) {
	// Such a path starts in that drive's current directory, and LookPath would skip PATH for it.
	if goos == "windows" && len(command) > 1 && command[1] == ':' && (len(command) == 2 || !strings.ContainsRune(`\/`, rune(command[2]))) {
		return "", fmt.Errorf("command %q names a drive but no folder on it: write the full path", command)
	}
	if strings.Contains(command, "/") || goos == "windows" && strings.Contains(command, `\`) {
		if !filepath.IsAbs(command) {
			command = filepath.Join(dir, command)
		}
		return command, nil
	}
	exe, err := childenv.LookPath(command)
	if err != nil {
		return "", fmt.Errorf("command %q not found on PATH", command)
	}
	return filepath.Abs(exe)
}

func (p *proc) exited() <-chan struct{} { return p.gone }

func (p *proc) exitReason() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.exitErr != nil {
		return "the order source exited: " + p.exitErr.Error()
	}
	return "the order source exited"
}

func (p *proc) logf(format string, a ...any) {
	log.Printf("source %s: %s", p.key, fmt.Sprintf(format, a...))
}

// Anything wrong with one line drops that line and goes on.
func (p *proc) read(f *os.File) {
	br := bufio.NewReaderSize(f, 64<<10)
	for {
		line, tooLong, err := readLine(br)
		if err != nil {
			return
		}
		if tooLong {
			p.logf("protocol error: a line over %d MiB was dropped", maxLine>>20)
			continue
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		p.handle(line)
	}
}

// A longer line is read to its end and reported as tooLong without being kept.
func readLine(br *bufio.Reader) (line []byte, tooLong bool, err error) {
	for {
		chunk, e := br.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > maxLine {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		switch {
		case e == nil:
			return line, tooLong, nil
		case errors.Is(e, bufio.ErrBufferFull):
		default:
			return nil, false, e
		}
	}
}

type message struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *rpcError       `json:"error"`
}

func (p *proc) handle(line []byte) {
	var m message
	if err := json.Unmarshal(line, &m); err != nil {
		p.logf("protocol error: a line that is not a JSON object was dropped")
		return
	}
	hasID := len(m.ID) > 0 && string(m.ID) != "null"
	switch {
	case m.Method != "" && !hasID:
		p.onNote(m.Method, m.Params)
	case m.Method != "":
		p.logf("protocol error: the plugin sent a request %q, which Admiral does not answer", m.Method)
		id := m.ID
		_ = p.write(map[string]any{"jsonrpc": "2.0", "id": id, "error": &rpcError{Code: -32601, Message: "Admiral takes no requests from plugins"}}, callTimeout)
	case hasID:
		id, err := strconv.ParseInt(string(m.ID), 10, 64)
		if err != nil {
			p.logf("protocol error: a reply with the id %s was dropped", m.ID)
			return
		}
		p.mu.Lock()
		ch := p.pending[id]
		delete(p.pending, id)
		p.mu.Unlock()
		if ch == nil {
			p.logf("protocol error: a reply to request %d, which is not waiting, was dropped", id)
			return
		}
		ch <- reply{m.Result, m.Error}
	default:
		p.logf("protocol error: a message with neither id nor method was dropped")
	}
}

func (p *proc) write(v any, timeout time.Duration) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_ = p.stdin.SetWriteDeadline(time.Now().Add(timeout))
	_, err = p.stdin.Write(append(data, '\n'))
	return err
}

// The plugin did nothing, so a caller that must not repeat a request may
// repeat this one.
type notSentError struct{ err error }

func (e *notSentError) Error() string { return e.err.Error() }
func (e *notSentError) Unwrap() error { return e.err }

func (p *proc) call(ctx context.Context, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	ch := make(chan reply, 1)
	p.mu.Lock()
	p.nextID++
	id := p.nextID
	p.pending[id] = ch
	p.mu.Unlock()
	forget := func() {
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
	}
	if err := p.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}, timeout); err != nil {
		forget()
		select {
		case <-p.gone:
			return nil, &notSentError{errors.New(p.exitReason())}
		default:
		}
		return nil, &notSentError{fmt.Errorf("could not write to the order source: %w", err)}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		return r.result, nil
	case <-p.gone:
		forget()
		select { // the answer may have arrived just before the exit
		case r := <-ch:
			if r.err != nil {
				return nil, r.err
			}
			return r.result, nil
		default:
		}
		return nil, errors.New(p.exitReason())
	case <-timer.C:
		forget()
		return nil, errTimeout
	case <-ctx.Done():
		forget()
		return nil, ctx.Err()
	}
}

func (p *proc) stop() {
	_ = p.stdin.Close()
	select {
	case <-p.gone:
		return
	case <-time.After(stopGrace):
	}
	p.kill()
}

func (p *proc) kill() {
	_ = p.tree.Kill()
	select {
	case <-p.gone:
	case <-time.After(5 * time.Second):
	}
}

type linePrefixer struct {
	prefix string
	out    io.Writer
	mu     sync.Mutex
	buf    []byte
}

func (l *linePrefixer) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, b...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		fmt.Fprintf(l.out, "%s%s\n", l.prefix, l.buf[:i])
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > 64<<10 { // a plugin that never ends its line
		fmt.Fprintf(l.out, "%s%s\n", l.prefix, l.buf)
		l.buf = nil
	}
	return len(b), nil
}
