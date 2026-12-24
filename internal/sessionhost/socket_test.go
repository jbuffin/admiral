package sessionhost

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

func hashed(home, key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(home, "tmux", "f."+hex.EncodeToString(sum[:])[:16]+".sock")
}

func TestFleetSocketLowercasesTheKey(t *testing.T) {
	t.Parallel()
	got, err := FleetSocket("/h", "Alpha-1_x", []string{"Alpha-1_x", "beta"})
	if want := filepath.Join("/h", "tmux", "alpha-1_x.sock"); err != nil || got != want {
		t.Errorf("FleetSocket = %q, %v; want %q", got, err, want)
	}
}

func TestFleetSocketHashesKeysThatDifferOnlyInCase(t *testing.T) {
	t.Parallel()
	fleets := []string{"Alpha", "alpha", "beta", "f-0123456789abcdef"}
	seen := map[string]string{}
	for _, key := range fleets {
		got, err := FleetSocket("/h", key, fleets)
		if err != nil {
			t.Fatalf("FleetSocket(%q): %v", key, err)
		}
		if other, dup := seen[got]; dup {
			t.Errorf("%q and %q share the socket %s", key, other, got)
		}
		seen[got] = key
		switch key {
		case "Alpha", "alpha":
			if want := hashed("/h", key); got != want {
				t.Errorf("FleetSocket(%q) = %q, want %q", key, got, want)
			}
		case "beta", "f-0123456789abcdef":
			if want := filepath.Join("/h", "tmux", key+".sock"); got != want {
				t.Errorf("FleetSocket(%q) = %q, want %q: only a clash is hashed", key, got, want)
			}
		}
	}
}

func TestFleetSocketHashesAPathPastTheLimit(t *testing.T) {
	t.Parallel()
	home := "/" + strings.Repeat("h", 59) // "/tmux/" and ".sock" add 11 to the key's length
	atLimit := strings.Repeat("k", 103-len(home)-11)
	got, err := FleetSocket(home, atLimit, []string{atLimit})
	if want := filepath.Join(home, "tmux", atLimit+".sock"); err != nil || got != want || len(got) != 103 {
		t.Errorf("a 103-byte path: got %q (%d), %v; want it unchanged", got, len(got), err)
	}
	over := atLimit + "k"
	got, err = FleetSocket(home, over, []string{over})
	if want := hashed(home, over); err != nil || got != want {
		t.Errorf("a 104-byte path: got %q, %v; want the hashed %q", got, err, want)
	}
}

func TestFleetSocketRefusesAPathThatCannotFit(t *testing.T) {
	t.Parallel()
	home := "/" + strings.Repeat("h", 90)
	got, err := FleetSocket(home, "alpha", []string{"alpha"})
	if err == nil || !strings.Contains(err.Error(), filepath.FromSlash(home)) {
		t.Errorf("FleetSocket = %q, %v; want an error naming the path under %s", got, err, home)
	}
}

func TestFleetSocketRejectsAKeyThatIsNotAFleetKey(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"", "a b", "a/b", "..", "a.b", "é"} {
		if got, err := FleetSocket("/h", key, []string{key}); err == nil {
			t.Errorf("FleetSocket(%q) = %q, want an error", key, got)
		}
	}
}

func TestEnsureTmuxDirCreatesItPrivate(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no tmux, so no tmux directory passes")
	}
	home := t.TempDir()
	got, err := EnsureTmuxDir(home)
	if want := filepath.Join(home, "tmux"); err != nil || got != want {
		t.Fatalf("EnsureTmuxDir = %q, %v; want %q", got, err, want)
	}
	if fi, err := os.Lstat(got); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Errorf("the directory is %v, %v; want a 0700 directory", fi, err)
	}
	if again, err := EnsureTmuxDir(home); err != nil || again != got {
		t.Errorf("a second call = %q, %v; want %q", again, err, got)
	}
}

func TestEnsureTmuxDirRefusesWhatIsNotAPrivateDirectory(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no tmux, so no tmux directory passes")
	}
	cases := map[string]func(t *testing.T, path string){
		"a symlink": func(t *testing.T, path string) {
			if err := os.Symlink(t.TempDir(), path); err != nil {
				t.Fatal(err)
			}
		},
		"a file": func(t *testing.T, path string) {
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"a 0755 directory": func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := testexe.ChmodDir(path, 0o755); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, plant := range cases {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			path := filepath.Join(home, "tmux")
			plant(t, path)
			if got, err := EnsureTmuxDir(home); err == nil {
				t.Errorf("EnsureTmuxDir = %q, want an error", got)
			}
			if name == "a 0755 directory" {
				if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o755 {
					t.Errorf("mode is %o after the refusal, want 0755: it must not fix the mode", fi.Mode().Perm())
				}
			}
		})
	}
}
