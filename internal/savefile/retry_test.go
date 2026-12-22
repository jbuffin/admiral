// When a rename is tried again, on a fake clock.
package savefile

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

type stepClock struct{ now time.Time }

func (c *stepClock) Now() time.Time        { return c.now }
func (c *stepClock) Sleep(d time.Duration) { c.now = c.now.Add(d) }

// held fails the first n attempts with errno, wrapped as a rename returns it.
func held(t *testing.T, calls *int, n int, errno syscall.Errno) func() error {
	return func() error {
		*calls++
		if *calls > 10_000 {
			t.Fatal("retry never gives up, or does not wait between attempts")
		}
		if *calls <= n {
			return &os.LinkError{Op: "renameat", Old: "a", New: "b", Err: errno}
		}
		return nil
	}
}

// ERROR_ACCESS_DENIED and ERROR_SHARING_VIOLATION on Windows.
var heldErrnos = []syscall.Errno{5, 32}

func TestAHeldFileIsRetriedOnWindowsUntilItIsFree(t *testing.T) {
	for _, errno := range heldErrnos {
		calls, clk := 0, &stepClock{}
		if err := retry("windows", clk, held(t, &calls, 3, errno)); err != nil || calls != 4 {
			t.Errorf("errno %d: retry = %v after %d attempts, want success on the 4th", errno, err, calls)
		}
		if clk.now.IsZero() {
			t.Errorf("errno %d: retried without waiting", errno)
		}
	}
}

func TestAFileHeldForGoodFailsAfterAboutTwoSecondsWithTheRenameError(t *testing.T) {
	for _, errno := range heldErrnos {
		calls, clk := 0, &stepClock{}
		err := retry("windows", clk, held(t, &calls, 10_000, errno))
		if !errors.Is(err, errno) {
			t.Errorf("errno %d: retry = %v, want the rename's own error", errno, err)
		}
		if waited := clk.now.Sub(time.Time{}); waited < 1500*time.Millisecond || waited > 3*time.Second {
			t.Errorf("errno %d: gave up after %v and %d attempts, want about 2s", errno, waited, calls)
		}
	}
}

func TestAnyOtherRenameErrorOnWindowsFailsAtOnce(t *testing.T) {
	calls, clk := 0, &stepClock{}
	// ERROR_FILE_NOT_FOUND
	err := retry("windows", clk, held(t, &calls, 10_000, 2))
	if !errors.Is(err, syscall.Errno(2)) || calls != 1 || !clk.now.IsZero() {
		t.Errorf("retry = %v after %d attempts, want errno 2 after 1 with no wait", err, calls)
	}
}

func TestNothingIsRetriedOffWindows(t *testing.T) {
	// 5 and 32 are EIO and EPIPE there, not a file that will come free.
	for _, goos := range []string{"darwin", "linux"} {
		for _, errno := range heldErrnos {
			calls, clk := 0, &stepClock{}
			err := retry(goos, clk, held(t, &calls, 10_000, errno))
			if !errors.Is(err, errno) || calls != 1 || !clk.now.IsZero() {
				t.Errorf("%s errno %d: retry = %v after %d attempts, want 1 with no wait", goos, errno, err, calls)
			}
		}
	}
}
