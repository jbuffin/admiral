package sessionhost

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestFindingNoHostHasTheWatcherLookAtOnce(t *testing.T) {
	dialed := make(chan struct{}, 3)
	h, err := NewPipeHost(func(context.Context) (net.Conn, error) {
		dialed <- struct{}{}
		return nil, ErrNoHost
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	// No redial comes due, so a third dial is one asked for.
	h.(*pipeHost).after = func(time.Duration) <-chan time.Time { return nil }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); h.Run(ctx) }()
	defer func() { cancel(); <-done }()
	<-dialed

	if err := Outdated(t.Context(), h); err != nil {
		t.Fatalf("Outdated = %v", err)
	}
	<-dialed
	<-dialed
}
