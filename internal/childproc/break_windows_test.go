//go:build windows

package childproc_test

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"testing"

	"github.com/jbuffin/admiral/internal/childproc"
)

// Set up in init, ahead of TestMain's roles, so these two need no case there.
func init() {
	role := os.Getenv(roleVar)
	if role != "breakable" && role != "ignores-break" {
		return
	}
	broke := make(chan os.Signal, 8)
	signal.Notify(broke, os.Interrupt)
	if err := os.WriteFile(os.Getenv("PIDFILE"), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "ready")
	if role == "breakable" {
		<-broke
		fmt.Fprintln(os.Stderr, "broke")
		os.Exit(0)
	}
	for s := bufio.NewScanner(os.Stdin); s.Scan(); {
		fmt.Fprintln(os.Stderr, "pong")
	}
	os.Exit(0)
}

func TestStopBreaksATreeInItsOwnProcessGroup(t *testing.T) {
	cmd := helper("breakable")
	p, proc := start(t, cmd, childproc.NewProcessGroup())
	defer proc.Close()
	p.ready()
	if err := proc.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	p.expect("broke")
	if err := wait(t, cmd); err != nil {
		t.Errorf("Wait = %v, want a clean exit", err)
	}
}

func TestKillStillEndsATreeThatIgnoresTheBreak(t *testing.T) {
	cmd := helper("ignores-break")
	p, proc := start(t, cmd, childproc.NewProcessGroup())
	defer proc.Close()
	p.ready()
	if err := proc.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	p.expectAlive()
	if err := proc.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	_ = wait(t, cmd)
	p.expectGone()
}
