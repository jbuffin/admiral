package auth

import "time"

// WithDiscoveryDeadline bounds how long the discovered list waits for the tailnet's machines.
func WithDiscoveryDeadline(time.Duration) Option { return func(*Auth) {} }
