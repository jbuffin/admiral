package launcher

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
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
	otherVolume := func(oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: windows.ERROR_NOT_SAME_DEVICE}
	}
	for name, start := range map[string]func(home, exe string) error{
		"hard link": LinkBinary,
		"copy":      func(home, exe string) error { return linkBinary("windows", home, exe, otherVolume) },
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			old := fakeAdmiral(t, string(self))
			if err := start(home, old); err != nil {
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
			if line, err := bufio.NewReader(stdout).ReadString('\n'); line != "ready\n" {
				t.Fatalf("the old admiral.exe did not start: %q, %v", line, err)
			}

			// The same binary again, as at a restart, and then an upgraded one.
			for _, version := range []struct{ exe, contents string }{{old, string(self)}, {fakeAdmiral(t, "new"), "new"}} {
				if err := start(home, version.exe); err != nil {
					t.Fatalf("start while the old admiral.exe runs: %v", err)
				}
				if got, err := os.ReadFile(link); err != nil || string(got) != version.contents {
					t.Errorf("admiral.exe does not follow %s: %d bytes, %v", version.exe, len(got), err)
				}
				a, errA := os.Stat(version.exe)
				b, errB := os.Stat(link)
				if errA != nil || errB != nil || os.SameFile(a, b) != (name == "hard link") {
					t.Errorf("%s: wrong kind of file for %s (%v, %v)", name, version.exe, errA, errB)
				}
			}
		})
	}
}
