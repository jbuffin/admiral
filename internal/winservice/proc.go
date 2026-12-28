package winservice

import (
	"errors"
	"fmt"
	"time"
)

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

// Processes finds a user's supervisors and supervised servers. within is how long one that can't be read has to end.
type Processes interface {
	Supervisors(sid string, within time.Duration) ([]Proc, error)
	Servers(sid string, within time.Duration) ([]Proc, error)
}

// judge decides whether p is one asked for, from how its read went. A process on its way out can refuse to be
// read before its handle says it has ended, so one that can't be read is given within to end.
func judge(p Proc, match bool, err error, within time.Duration) (bool, error) {
	if err == nil {
		return match && !p.Wait(0), nil
	}
	if p.Wait(within) {
		return false, nil
	}
	return false, fmt.Errorf("it is still running and can't be read: %w", err)
}

// someArgs is a command line as read; one on its way out can read back empty.
func someArgs(args []string, err error) ([]string, error) {
	if err == nil && len(args) == 0 {
		err = errors.New("no command line")
	}
	return args, err
}
