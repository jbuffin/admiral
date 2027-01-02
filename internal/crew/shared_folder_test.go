package crew

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestASidecarOnlyNamesAFileInItsOwnKindsFolder(t *testing.T) {
	const zeros = "0000000000000000000000000000000000000000"
	for _, tc := range []struct {
		folder, path string
		refusal      string
	}{
		{folder: "missions", path: "missions/sweep.md"},
		{folder: "missions", path: "crew/sweep.md", refusal: "path must be missions/<file>.md"},
		{folder: "crew", path: "missions/sweep.md", refusal: "path must be crew/<file>.md"},
	} {
		dir := t.TempDir()
		sidecar := `{"version":1,"host":"github.com","repo":"octocat/admiral-crew","path":"` + tc.path + `","upstream_name":"sweep","commit":"` + zeros +
			`","tag":null,"upstream_blob":"` + zeros + `","content_sha256":"` + zeros + zeros[:24] +
			`","imported_at":"2026-01-01T00:00:00Z","updated_at":"2026-01-01T00:00:00Z"}`
		if err := os.WriteFile(filepath.Join(dir, "sweep"+SidecarSuffix), []byte(sidecar), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadSidecarIn(tc.folder, dir, realPath(dir), "sweep", []byte("x"))
		switch {
		case tc.refusal == "" && (err != nil || got == nil || got.Repo != "admiral-crew"):
			t.Errorf("%s sidecar naming %s: %+v, %v; want it read", tc.folder, tc.path, got, err)
		case tc.refusal != "" && (err == nil || !strings.Contains(err.Error(), tc.refusal)):
			t.Errorf("%s sidecar naming %s: error %v, want %q", tc.folder, tc.path, err, tc.refusal)
		}
	}
}
