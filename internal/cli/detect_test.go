package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func TestAnIdentityFolderThatCannotBeResolvedHidesNoHarnessOrRoot(t *testing.T) {
	for name, broken := range map[string]func(t *testing.T, userHome string){
		"a dangling link": func(t *testing.T, userHome string) {
			link(t, filepath.Join(userHome, "gone"), filepath.Join(userHome, ".codex-old"))
		},
		"a link loop": func(t *testing.T, userHome string) {
			link(t, filepath.Join(userHome, ".codex-old"), filepath.Join(userHome, ".codex-old"))
		},
		"a link into an unreadable folder": func(t *testing.T, userHome string) {
			if os.Getuid() == 0 {
				t.Skip("root reads every folder")
			}
			locked := filepath.Join(t.TempDir(), "locked")
			if err := os.MkdirAll(filepath.Join(locked, "codex"), 0o755); err != nil {
				t.Fatal(err)
			}
			link(t, filepath.Join(locked, "codex"), filepath.Join(userHome, ".codex-old"))
			if err := testexe.ChmodDir(locked, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { testexe.ChmodDir(locked, 0o755) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			userHome := t.TempDir()
			bin := filepath.Join(userHome, "tools")
			for _, d := range []string{bin, filepath.Join(userHome, "code", "app", ".git")} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			testexe.Write(t, filepath.Join(bin, "claude"), "#!/bin/sh\n")
			broken(t, userHome)
			got := Detect(userHome, bin, filepath.Join(userHome, ".admiral"), nil)
			if got.Harness["claude"] == "" {
				t.Error("claude on PATH was not found")
			}
			if !slices.ContainsFunc(got.Suggested, func(r string) bool { return filepath.Base(r) == "code" }) {
				t.Errorf("suggested roots = %v, want code", got.Suggested)
			}
		})
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsWrapperMatchesWithoutItsExtensionOrCase(t *testing.T) {
	for _, path := range []string{"C:/bin/claude-work.exe", "C:/bin/Claude-Work.EXE"} {
		d := Detection{goos: "windows", Wrappers: []string{path}}
		if got, ok := d.WrapperFor("claude", "work"); !ok || got != path {
			t.Errorf("WrapperFor = %q, %v; want %s", got, ok, path)
		}
	}
}

func TestWindowsDetectionReportsABatchWrapperAsUnusableAndNeverOffersIt(t *testing.T) {
	d := Detection{goos: "windows", BatchWrappers: []string{"C:/bin/claude-work.cmd"}}
	if got, ok := d.WrapperFor("claude", "work"); ok {
		t.Errorf("WrapperFor offers %s", got)
	}
	var report strings.Builder
	d.Report(&report)
	if want := "Wrapper: C:/bin/claude-work.cmd (unusable: "; !strings.Contains(report.String(), want) {
		t.Errorf("report = %q, want a line with %q", report.String(), want)
	}
}
