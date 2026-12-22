package config

import (
	"path/filepath"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestTheIdentityDirectoryIsTheOneAChildWouldUse(t *testing.T) {
	userHome := t.TempDir()
	testexe.SetHome(t, userHome)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(userHome, "session"))
	t.Cleanup(childenv.Use(func() []string { return []string{} }))
	if got, want := IdentityDir("claude", nil), filepath.Join(userHome, ".claude"); got != want {
		t.Errorf("IdentityDir = %q, want %q", got, want)
	}
}
