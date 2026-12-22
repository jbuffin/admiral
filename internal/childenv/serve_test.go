package childenv

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestServeStopsWhenWindowsGivesNoFirstBlock(t *testing.T) {
	denied := errors.New("access is denied")
	restore, err := serve("windows", func() ([]string, error) { return nil, denied }, t.Logf)
	restore()
	if !errors.Is(err, denied) || !strings.Contains(err.Error(), "environment block") {
		t.Errorf("err = %v; want one naming the environment block and why", err)
	}
}

func TestALaterFailureKeepsTheLastBlockAndLogsOncePerRun(t *testing.T) {
	block, fail, logs := "A=1", false, 0
	t.Setenv("ADMIRAL_HOME", "")
	restore, err := serve("windows", func() ([]string, error) {
		if fail {
			return nil, errors.New("no")
		}
		return []string{block}, nil
	}, func(string, ...any) { logs++ })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	child := func(want string) {
		t.Helper()
		if got := Base(); !slices.Contains(got, want) {
			t.Errorf("a child got %q, want %s", got, want)
		}
	}
	block = "A=2"
	child("A=2")
	fail = true
	child("A=2")
	child("A=2")
	if logs != 1 {
		t.Errorf("logged %d times for one run of failures", logs)
	}
	fail, block = false, "A=3"
	child("A=3")
	fail = true
	child("A=3")
	if logs != 2 {
		t.Errorf("logged %d times for two runs of failures", logs)
	}
}
