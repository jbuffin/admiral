// Package hostpipe finds, starts and ends the home's admiral host, and serves its pipe.
package hostpipe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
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
	// Wait returns once the process has exited, or with ctx's error.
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
	// Server is the process at the other end of a connection Dial made.
	Server func(conn net.Conn) (Process, error)
	After  func(time.Duration) <-chan time.Time
}

// Client is the server's hold on the home's host.
type Client struct {
	system System
	// exe is this build's copy, which a host is started from.
	exe     string
	version string
}

func New(system System, exe, version string) *Client {
	return &Client{system: system, exe: exe, version: version}
}

// Dial connects to the host that is running and starts none.
func (c *Client) Dial(ctx context.Context) (net.Conn, error) { return c.system.Dial(ctx) }

// DialOrStart connects to the home's host, starting one if none serves the pipe.
func (c *Client) DialOrStart(ctx context.Context) (net.Conn, error) {
	conn, err := c.system.Dial(ctx)
	if !errors.Is(err, sessionhost.ErrNoHost) {
		return conn, err
	}
	// Of two starts the loser's host exits, so the pipe decides, not what Launch says.
	launched := c.system.Launch(ctx, c.exe)
	conn, err = c.system.Dial(ctx)
	if err != nil && launched != nil {
		return nil, fmt.Errorf("%w: starting it: %w", err, launched)
	}
	return conn, err
}

// Retire ends a host that runs another build and holds nothing, so that the next start runs this one.
// Any other host stays.
func (c *Client) Retire(ctx context.Context) error {
	conn, host, err := c.serving(ctx)
	if conn == nil {
		return err
	}
	defer conn.Close()
	defer host.Close()
	image, err := host.Image()
	if err != nil {
		return fmt.Errorf("find what the session host runs: %w", err)
	}
	ours, err := sameFile(image, c.exe)
	if err != nil || ours {
		return err
	}
	bounded, cancel := c.within(ctx)
	defer cancel()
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
	conn, host, err := c.serving(ctx)
	if conn == nil {
		return err
	}
	defer conn.Close()
	defer host.Close()
	bounded, cancel := c.within(ctx)
	defer cancel()
	// A host that cannot be asked, or does not answer, still has to go.
	_ = sessionhost.ShutdownHost(bounded, conn, c.version, false)
	if host.Wait(bounded) == nil {
		c.prune()
		return nil
	}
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
	conn, err := c.system.Dial(ctx)
	if errors.Is(err, sessionhost.ErrNoHost) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	host, err := c.system.Server(conn)
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("find the session host's process: %w", err)
	}
	return conn, host, nil
}

// within is ctx canceled once a host has had long enough to go.
func (c *Client) within(ctx context.Context) (context.Context, context.CancelFunc) {
	bounded, cancel := context.WithCancel(ctx)
	late := c.system.After(exitBound)
	go func() {
		select {
		case <-late:
			cancel()
		case <-bounded.Done():
		}
	}()
	return bounded, cancel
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
