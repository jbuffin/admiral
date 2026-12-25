// Package hostpipe finds, starts and ends the home's admiral host, and serves its pipe.
package hostpipe

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// PipeName is the pipe the host of the Admiral home at dir serves.
func PipeName(dir string) string { return `\\.\pipe\admiral-` + home.ID(dir) }

// exitBound is how long a host has to go once told to.
const exitBound = 10 * time.Second

// Process is the process serving a host's pipe.
type Process interface {
	Image() (string, error)
	// Wait returns once the process has exited, or with ctx's error. One already gone is nil whatever ctx says.
	Wait(ctx context.Context) error
	Kill() error
	Close() error
}

// System is what a Client asks of the machine.
type System struct {
	// Dial connects to the home's host, failing with ErrNoHost only when nothing serves the pipe.
	Dial func(ctx context.Context) (net.Conn, error)
	// Launch starts exe as the home's host and returns once it listens or has exited.
	Launch func(ctx context.Context, exe string) error
	// Server is the process at the other end of a connection Dial made, or ErrNoHost if it has gone.
	Server func(conn net.Conn) (Process, error)
	After  func(time.Duration) <-chan time.Time
	// Restore puts this build's copy back at copied.
	Restore func(copied string) error
}

// Client is the server's hold on the home's host. It keeps the process of the host it last reached, so that
// one that stops answering can still be ended.
type Client struct {
	system System
	// exe is this build's copy, which a host is started from.
	exe     string
	version string
	mu      sync.Mutex
	held    Process
	// ending is the held process while Restart ends it, so a dial still sees it.
	ending Process
}

func New(system System, exe, version string) *Client {
	return &Client{system: system, exe: exe, version: version}
}

// Dial connects to the host that is running and starts none.
func (c *Client) Dial(ctx context.Context) (net.Conn, error) {
	conn, err := c.system.Dial(ctx)
	if errors.Is(err, sessionhost.ErrNoHost) {
		if closing := c.closing(c.both); closing != nil {
			return nil, closing
		}
	} else if err != nil {
		// A closing host that still has a client answers "busy" until the dial times out, which only
		// Restart's own hold tells from one that hangs.
		if closing := c.closing(c.beingEnded); closing != nil {
			return nil, fmt.Errorf("%w: %w", closing, err)
		}
	}
	if err != nil {
		return nil, err
	}
	// A process that cannot be had only costs Restart its way to end a host that stops answering.
	if host, err := c.system.Server(conn); err == nil {
		c.hold(host)
	}
	return conn, nil
}

func (c *Client) hold(host Process) {
	c.mu.Lock()
	old := c.held
	c.held = host
	c.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

// spent ends a Wait at once, so that it only looks.
var spent = func() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}()

func (c *Client) both() []Process       { return []Process{c.held, c.ending} }
func (c *Client) beingEnded() []Process { return []Process{c.ending} }

// closing is ErrHostClosing while one of hosts has not exited: a host gives up its pipe before it ends its programs.
func (c *Client) closing(hosts func() []Process) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, host := range hosts() {
		if host != nil && host.Wait(spent) != nil {
			return sessionhost.ErrHostClosing
		}
	}
	return nil
}

func (c *Client) end(host Process) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ending = host
}

// take moves the held process to ending, so that no later dial closes it while it is in use.
func (c *Client) take() Process {
	c.mu.Lock()
	defer c.mu.Unlock()
	host := c.held
	if host != nil {
		c.held, c.ending = nil, host
	}
	return host
}

// giveBack keeps a host that could not be ended, unless a later dial has reached another.
func (c *Client) giveBack(host Process) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ending = nil
	if c.held != nil {
		_ = host.Close()
		return
	}
	c.held = host
}

// drop closes a taken process that is done with.
func (c *Client) drop(host Process) error {
	c.mu.Lock()
	c.ending = nil
	c.mu.Unlock()
	return host.Close()
}

// DialOrStart connects to the home's host, starting one if none serves the pipe.
func (c *Client) DialOrStart(ctx context.Context) (net.Conn, error) {
	conn, err := c.Dial(ctx)
	if !errors.Is(err, sessionhost.ErrNoHost) {
		return conn, err
	}
	if err := c.restoreCopy(); err != nil {
		return nil, fmt.Errorf("%w: starting it: %w", sessionhost.ErrNoHost, err)
	}
	// Of two starts the loser's host exits, so the pipe decides, not what Launch says.
	launched := c.system.Launch(ctx, c.exe)
	conn, err = c.Dial(ctx)
	if err != nil && launched != nil {
		return nil, fmt.Errorf("%w: starting it: %w", err, launched)
	}
	return conn, err
}

// restoreCopy puts this build's copy back if another build's start removed it.
func (c *Client) restoreCopy() error {
	if _, err := os.Stat(c.exe); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return c.system.Restore(c.exe)
}

// Retire ends a host that runs another build and holds nothing, so that the next start runs this one.
// Any other host stays.
func (c *Client) Retire(ctx context.Context) (failed error) {
	bounded, cancel := c.within(ctx)
	defer cancel()
	defer func() {
		if failed != nil && ctx.Err() == nil && context.Cause(bounded) == sessionhost.ErrHostStayed {
			failed = sessionhost.ErrHostStayed
		}
	}()
	conn, host, err := c.serving(bounded)
	if conn == nil {
		return err
	}
	defer conn.Close()
	defer host.Close()
	image, err := host.Image()
	if err != nil {
		return fmt.Errorf("find what the session host runs: %w", err)
	}
	if err := c.restoreCopy(); err != nil {
		return err
	}
	ours, err := sameFile(image, c.exe)
	if err != nil || ours {
		return err
	}
	err = sessionhost.ShutdownHost(bounded, conn, c.version, true)
	if errors.Is(err, sessionhost.ErrHostNotEmpty) {
		return nil
	}
	if err != nil {
		return err
	}
	// No termination here: a host slow to go may still be ending programs.
	if err := host.Wait(bounded); err != nil {
		return err
	}
	c.prune()
	return nil
}

// Restart ends the host and everything in it, terminating one that has not gone in time.
func (c *Client) Restart(ctx context.Context) error {
	bounded, cancel := c.within(ctx)
	defer cancel()
	conn, host, err := c.serving(bounded)
	if err != nil {
		return c.endUnreached(ctx, bounded, err)
	}
	if conn == nil {
		return nil
	}
	defer conn.Close()
	defer host.Close()
	c.end(host)
	defer c.end(nil)
	// A host that cannot be asked, or does not answer, still has to go.
	_ = sessionhost.ShutdownHost(bounded, conn, c.version, false)
	if host.Wait(bounded) == nil {
		c.prune()
		return nil
	}
	return c.terminate(ctx, host)
}

// endUnreached is Restart for a host that let no new connection in: the one held is waited for if it is
// already closing, and terminated otherwise.
func (c *Client) endUnreached(ctx, bounded context.Context, cause error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	closing := errors.Is(cause, sessionhost.ErrHostClosing)
	if !closing && context.Cause(bounded) != sessionhost.ErrHostStayed {
		return cause
	}
	host := c.take()
	if host == nil {
		return sessionhost.ErrHostUnreached
	}
	if host.Wait(bounded) == nil {
		if closing {
			c.prune()
			return c.drop(host)
		}
		// One that has gone was an earlier host, not the one that is not answering.
		_ = c.drop(host)
		return sessionhost.ErrHostUnreached
	}
	if err := c.terminate(ctx, host); err != nil {
		c.giveBack(host)
		return err
	}
	return c.drop(host)
}

func (c *Client) terminate(ctx context.Context, host Process) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := host.Kill(); err != nil {
		return fmt.Errorf("terminate the session host: %w", err)
	}
	if err := host.Wait(ctx); err != nil {
		return err
	}
	c.prune()
	return nil
}

// prune removes the copies of other builds once a host has gone. A client with no copy of its own removes none.
func (c *Client) prune() {
	if filepath.IsAbs(c.exe) {
		prune(filepath.Dir(c.exe), c.exe)
	}
}

// serving is a connection and the process behind it; the process is taken before anything can end it.
// With no host all three are nil.
func (c *Client) serving(ctx context.Context) (net.Conn, Process, error) {
	conn, err := c.Dial(ctx)
	if errors.Is(err, sessionhost.ErrNoHost) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	host, err := c.system.Server(conn)
	if err != nil {
		_ = conn.Close()
		if errors.Is(err, sessionhost.ErrNoHost) {
			return nil, nil, c.closing(c.both)
		}
		return nil, nil, fmt.Errorf("find the session host's process: %w", err)
	}
	return conn, host, nil
}

// within is ctx canceled, with ErrHostStayed as its cause, once a host has had long enough to go.
func (c *Client) within(ctx context.Context) (context.Context, context.CancelFunc) {
	bounded, cancel := context.WithCancelCause(ctx)
	late := c.system.After(exitBound)
	go func() {
		select {
		case <-late:
			cancel(sessionhost.ErrHostStayed)
		case <-bounded.Done():
		}
	}()
	return bounded, func() { cancel(nil) }
}

func sameFile(a, b string) (bool, error) {
	as, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bs, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	return os.SameFile(as, bs), nil
}
