package proctree

import (
	"context"
	"os"
	"testing"
)

func TestWindowsReadsThisProcessesParent(t *testing.T) {
	got, ok := Parent(context.Background())(os.Getpid())
	if !ok || got != os.Getppid() {
		t.Errorf("Parent(own pid) = %d, %v; want %d", got, ok, os.Getppid())
	}
}
