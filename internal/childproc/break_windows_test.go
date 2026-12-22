//go:build windows

package childproc_test

import (
	"testing"

	"github.com/jbuffin/admiral/internal/childproc"
)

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
