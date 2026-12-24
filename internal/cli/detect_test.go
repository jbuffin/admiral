package cli

import (
	"strings"
	"testing"
)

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
