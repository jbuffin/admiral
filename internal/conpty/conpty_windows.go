package conpty

import "errors"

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
type Pane struct{}

var errNotImplemented = errors.New("conpty: not implemented")

// Start starts the program in a pseudoconsole and a kill-on-close job of its own.
func Start(Config) (*Pane, error) { return nil, errNotImplemented }

// Read gives what the pane printed, and an error once the program has ended and all of it was read.
func (p *Pane) Read([]byte) (int, error) { return 0, errNotImplemented }

// Write puts bytes into the program's input, and reports os.ErrClosed once it takes no more.
func (p *Pane) Write([]byte) (int, error) { return 0, errNotImplemented }

// PID is the program's process id.
func (p *Pane) PID() int { return 0 }

// Resize sets the pseudoconsole's size.
func (p *Pane) Resize(cols, rows int) error { return errNotImplemented }

// Stop closes the pseudoconsole, which asks the program to end.
func (p *Pane) Stop() error { return errNotImplemented }

// Kill ends the job: the program and everything it started.
func (p *Pane) Kill() error { return errNotImplemented }

// Wait is called once; it returns the exit status when the program has ended, after ending whatever it left.
func (p *Pane) Wait() int { return 0 }
