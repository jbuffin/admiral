package winservice

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// looked is a process that has, or hasn't, ended: at once, or once it is waited for.
type looked struct {
	Proc
	ended, ends bool
	waits       []time.Duration
}

func (l *looked) Wait(d time.Duration) bool {
	l.waits = append(l.waits, d)
	return l.ended || l.ends && d > 0
}

func TestAProcessOnItsWayOutIsWaitedForAndNotAFailure(t *testing.T) {
	p := &looked{ends: true}
	found, err := judge(p, false, errors.New("no command line"), time.Minute)
	if found || err != nil {
		t.Errorf("found %v, err %v", found, err)
	}
	// Not taken as gone before its handle says so.
	if !slices.Contains(p.waits, time.Minute) {
		t.Errorf("waited %v", p.waits)
	}
}

func TestAProcessThatStaysAndCannotBeReadIsAnError(t *testing.T) {
	unread := errors.New("no command line")
	found, err := judge(&looked{}, false, unread, time.Minute)
	if found || !errors.Is(err, unread) || !strings.Contains(err.Error(), "still running") {
		t.Errorf("found %v, err %v", found, err)
	}
}

func TestAProcessThatReadsIsNeverWaitedFor(t *testing.T) {
	for _, match := range []bool{true, false} {
		p := &looked{}
		found, err := judge(p, match, nil, time.Minute)
		if found != match || err != nil || slices.Contains(p.waits, time.Minute) {
			t.Errorf("match %v: found %v, err %v, waited %v", match, found, err, p.waits)
		}
	}
	if found, _ := judge(&looked{ended: true}, true, nil, time.Minute); found {
		t.Error("a process that has ended was found")
	}
}

func TestAnEmptyCommandLineIsOneThatCouldNotBeRead(t *testing.T) {
	if _, err := someArgs([]string{}, nil); err == nil {
		t.Error("no error")
	}
	if args, err := someArgs([]string{"admiral.exe"}, nil); err != nil || len(args) != 1 {
		t.Errorf("args %v, err %v", args, err)
	}
}
