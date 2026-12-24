// A transcript named by another spelling of the config directory is still under it.
package transcriptfs_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/transcriptfs"
)

func TestResolveAcceptsATranscriptSpelledThroughTheDataVolume(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Data volume is a Mac's second spelling")
	}
	config, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(config, "projects", "p", "s.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := transcriptfs.ResolveFor("claude", config, p); err != nil {
		t.Fatalf("the real spelling: %v", err)
	}
	_, rel, err := transcriptfs.ResolveFor("claude", config, filepath.Join("/System/Volumes/Data", p))
	if err != nil || rel != filepath.Join("p", "s.jsonl") {
		t.Errorf("rel = %q, err = %v, want p/s.jsonl", rel, err)
	}
}
