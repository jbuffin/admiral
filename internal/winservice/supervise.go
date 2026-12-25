package winservice

import "time"

const (
	firstDelay = time.Second
	maxDelay   = time.Minute
	// healthyRun is how long a run lasts for the next crash to count as a new one.
	healthyRun = time.Minute
)

// Supervisor keeps the server running until it exits 0.
type Supervisor struct {
	// Start starts the server; wait blocks until it exits and answers its code.
	Start func() (wait func() int, err error)
	Now   func() time.Time
	Sleep func(time.Duration)
	Logf  func(string, ...any)
}

// Run returns once the server exits 0, and never gives up before that.
func (s Supervisor) Run() {
	delay := firstDelay
	for {
		started := s.Now()
		wait, err := s.Start()
		code := 0
		if err == nil {
			if code = wait(); code == 0 {
				return
			}
		}
		if s.Now().Sub(started) >= healthyRun {
			delay = firstDelay
		}
		if err != nil {
			s.Logf("admiralw: the server did not start: %v; trying again in %s", err, delay)
		} else {
			s.Logf("admiralw: the server exited with code %d; restarting in %s", code, delay)
		}
		s.Sleep(delay)
		delay = min(2*delay, maxDelay)
	}
}
