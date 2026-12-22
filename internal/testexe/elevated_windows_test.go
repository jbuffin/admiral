package testexe_test

import (
	"testing"

	"golang.org/x/sys/windows"
)

// An elevated run tests a configuration Admiral refuses, so the CI job must not have one.
func TestWindowsTestsDoNotRunElevated(t *testing.T) {
	if windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("the tests run elevated; run them as a standard user, as the windows CI job does")
	}
}
