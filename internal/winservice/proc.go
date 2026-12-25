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

// SupervisedFlag marks a supervised server on its command line, where it can be found once its supervisor has gone.
const SupervisedFlag = "--supervised"

// Processes finds a user's supervisors and supervised servers.
type Processes interface {
	Supervisors(sid string) ([]Proc, error)
	Servers(sid string) ([]Proc, error)
}
