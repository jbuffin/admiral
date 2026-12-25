package winservice

import "time"

// Proc is one running process, held open so its PID stays its own.
type Proc interface {
	PID() int
	// Wait reports whether the process ended within d.
	Wait(d time.Duration) bool
	Kill() error
	Close()
}

// Processes finds a user's supervisors and the servers they started.
type Processes interface {
	Supervisors(sid string) ([]Proc, error)
	Servers(supervisor Proc) ([]Proc, error)
}
