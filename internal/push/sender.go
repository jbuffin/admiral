package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// Target is one subscription and the device that holds it.
type Target struct {
	Device string
	Subscription
}

// Devices is where the sender finds its subscriptions and forgets the ones a push service says are gone.
type Devices interface {
	Subscriptions() []Target
	Drop(device, endpoint string)
}

type SenderConfig struct {
	Key     *Key
	Client  *http.Client
	Devices Devices
	// Queue is how many events wait for the sender; a fuller queue drops new ones.
	Queue int
	// Timeout bounds each request to a push service.
	Timeout time.Duration
	Now     func() time.Time
	// AfterFunc starts the timer that ends a request after Timeout; nil means time.AfterFunc.
	AfterFunc func(time.Duration, func()) (stop func())
	// CloseGrace bounds how long Close waits for sends before it cancels them.
	CloseGrace time.Duration
}

// pushTTL is how long a push service holds a message for an offline device: a stale question is noise.
const pushTTL = 3600

// errTimedOut ends a request that ran past the sender's Timeout.
var errTimedOut = errors.New("no answer within the timeout")

// Sender is the Sink for the Push outcome: it encrypts each event for every subscription and posts it, off the caller's goroutine.
type Sender struct {
	cfg SenderConfig

	mu     sync.Mutex
	closed bool
	queue  chan Decided
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

// closeGrace is how long Close lets queued and in-flight sends finish before it cancels them.
const closeGrace = 5 * time.Second

func NewSender(cfg SenderConfig) *Sender {
	if cfg.Queue < 1 {
		cfg.Queue = 64
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.AfterFunc == nil {
		cfg.AfterFunc = func(d time.Duration, f func()) func() {
			t := time.AfterFunc(d, f)
			return func() { t.Stop() }
		}
	}
	s := &Sender{cfg: cfg, queue: make(chan Decided, cfg.Queue)}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.wg.Add(1)
	go s.run()
	return s
}

// Deliver never blocks: an event that finds the queue full is dropped and logged.
func (s *Sender) Deliver(d Decided) {
	if d.Outcome != Push {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.queue <- d:
	default:
		log.Printf("push: queue full, dropped a notification")
	}
}

// Close sends what is queued and waits for requests in flight, then cancels whatever is still running after the grace period.
func (s *Sender) Close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(s.closeGrace()):
		s.cancel()
		<-done
	}
	s.cancel()
}

func (s *Sender) closeGrace() time.Duration {
	if s.cfg.CloseGrace > 0 {
		return s.cfg.CloseGrace
	}
	return closeGrace
}

func (s *Sender) run() {
	defer s.wg.Done()
	for d := range s.queue {
		s.fanOut(d)
	}
}

func (s *Sender) fanOut(d Decided) {
	defer recoverAndLog("event")
	body, err := json.Marshal(PayloadOf(d.Event))
	if err != nil {
		log.Printf("push: %v", err)
		return
	}
	var wg sync.WaitGroup
	for _, t := range s.cfg.Devices.Subscriptions() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer recoverAndLog("send")
			s.send(t, body)
		}()
	}
	wg.Wait()
}

// bare drops the URL a net/url error carries, which for a push endpoint is a capability.
func bare(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func recoverAndLog(what string) {
	if r := recover(); r != nil {
		log.Printf("push: panic in %s: %v", what, r)
	}
}

func (s *Sender) send(t Target, payload []byte) {
	// A capability URL: log the push service, never the path.
	host := "?"
	if u, err := url.Parse(t.Endpoint); err == nil {
		host = u.Host
	}
	sealed, err := Encrypt(t.Subscription, payload)
	if err != nil {
		log.Printf("push: not sent to %s: %v", host, bare(err))
		return
	}
	auth, err := AuthHeader(s.cfg.Key, t.Endpoint, s.cfg.Now())
	if err != nil {
		log.Printf("push: not sent to %s: %v", host, bare(err))
		return
	}
	ctx, cancel := context.WithCancelCause(s.ctx)
	defer cancel(nil)
	stop := s.cfg.AfterFunc(s.cfg.Timeout, func() { cancel(errTimedOut) })
	defer stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.Endpoint, bytes.NewReader(sealed))
	if err != nil {
		log.Printf("push: not sent to %s: %v", host, bare(err))
		return
	}
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", auth)
	req.Header.Set("TTL", strconv.Itoa(pushTTL))
	req.Header.Set("Urgency", "high")
	resp, err := s.cfg.Client.Do(req)
	if err != nil {
		if errors.Is(context.Cause(ctx), errTimedOut) {
			err = errTimedOut
		}
		log.Printf("push: not sent to %s: %v", host, bare(err))
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		s.cfg.Devices.Drop(t.Device, t.Endpoint)
		log.Printf("push: %s no longer holds a subscription (%d); dropped it", host, resp.StatusCode)
	case resp.StatusCode/100 != 2:
		log.Printf("push: %s answered %d", host, resp.StatusCode)
	}
}
