package sessionhost

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// A permanently malformed row of a known session must not make every Sync read five times and fail.
func TestSyncReadsOnceForAMalformedRowOfAKnownSession(t *testing.T) {
	t.Parallel()
	h, f, _ := knownShip(t, func(row paneRow) []string { return []string{row("ship", "new"), row("ship", "pane's own")} })
	if err := (&tmuxHost{host: h}).Sync(context.Background()); err != nil {
		t.Errorf("Sync = %v, want nil", err)
	}
	if got := titles(h)["ship"]; got != "old" || !slices.Equal(h.Unreadable(), []string{"ship"}) || f.reads != 1 {
		t.Errorf("title %q unreadable %v after %d reads, want old, [ship], 1", got, h.Unreadable(), f.reads)
	}
}

// More cut reads than one read's own retries leave the session unread, and Sync reads again until it is whole.
func TestSyncReadsAgainWhileARowOfAKnownSessionIsCut(t *testing.T) {
	t.Parallel()
	cutRead := cutAfter(20)
	h, f, _ := knownShip(t, cutRead, cutRead, cutRead, cutRead, whole("new"))
	if err := (&tmuxHost{host: h}).Sync(context.Background()); err != nil {
		t.Fatalf("Sync = %v, want nil", err)
	}
	if got := titles(h)["ship"]; got != "new" || len(h.Unreadable()) != 0 || f.reads != 5 {
		t.Errorf("title %q unreadable %v after %d reads, want new, none, 5", got, h.Unreadable(), f.reads)
	}
}

func TestSyncGivesUpWhenEveryReadIsCut(t *testing.T) {
	t.Parallel()
	h, f, _ := knownShip(t, cutAfter(20))
	err := (&tmuxHost{host: h}).Sync(context.Background())
	if err == nil || errors.Is(err, ErrHostUnavailable) {
		t.Errorf("Sync = %v, want an error that is not ErrHostUnavailable", err)
	}
	if want := syncReads * rowReads; f.reads != want {
		t.Errorf("%d reads, want %d", f.reads, want)
	}
}
