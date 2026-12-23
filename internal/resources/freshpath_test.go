package resources_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jbuffin/admiral/internal/childenv/childenvtest"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/resources"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestACheckNamedBareIsLookedUpOnTheBaseEnvironmentsPath(t *testing.T) {
	fresh, _ := childenvtest.SplitPath(t)
	if runtime.GOOS == "windows" {
		if err := os.WriteFile(filepath.Join(fresh, "fake-check.cmd"), []byte("@exit 0\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		testexe.Write(t, filepath.Join(fresh, "fake-check"), "#!/bin/sh\nexit 0\n")
	}
	cfg := &config.Config{Resources: map[string]config.Resource{"phone": {Capacity: 1, Check: []string{"fake-check"}}}}
	// The default timeout: a script's first run can be slow.
	set := resources.New(resources.Options{Config: func() *config.Config { return cfg }, Ships: func() []ships.Ship { return nil }})
	set.CheckNow()
	if got := set.State(); len(got) != 1 || got[0].Check != resources.CheckOK {
		t.Errorf("state = %+v, want the check ok", got)
	}
}
