package launcher

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestLinkBinaryHelper is the process that keeps an old bin\admiral.exe running until its stdin closes.
func TestLinkBinaryHelper(t *testing.T) {
	if os.Getenv("ADMIRAL_LINK_HELPER") != "1" {
		return
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func TestStartReplacesAdmiralExeWhileTheOldOneRuns(t *testing.T) {
	self, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	old := fakeAdmiral(t, string(self))
	if err := LinkBinary(home, old); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "bin", "admiral.exe")
	cmd := exec.Command(link, "-test.run=^TestLinkBinaryHelper$")
	cmd.Env = append(os.Environ(), "ADMIRAL_LINK_HELPER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		t.Fatalf("the old admiral.exe did not start: %q, %v", line, err)
	}

	// The same binary again, as at a restart, and then an upgraded one.
	for _, exe := range []string{old, fakeAdmiral(t, "new")} {
		if err := LinkBinary(home, exe); err != nil {
			t.Fatalf("start while the old admiral.exe runs: %v", err)
		}
		a, errA := os.Stat(exe)
		b, errB := os.Stat(link)
		if errA != nil || errB != nil || !os.SameFile(a, b) {
			t.Errorf("admiral.exe does not follow %s (%v, %v)", exe, errA, errB)
		}
	}
}
