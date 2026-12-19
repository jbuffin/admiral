package computer

import "testing"

func TestEachPlatformIsNamedTheWayItsOwnerSaysIt(t *testing.T) {
	for goos, want := range map[string]string{"darwin": "Mac", "windows": "PC", "linux": "computer", "freebsd": "computer", "": "computer"} {
		if got := Noun(goos); got != want {
			t.Errorf("Noun(%q) = %q, want %q", goos, got, want)
		}
	}
}

func TestThisAndTheReadAsPhrases(t *testing.T) {
	if got := This("linux"); got != "this computer" {
		t.Errorf("This(linux) = %q", got)
	}
	if got := This("darwin"); got != "this Mac" {
		t.Errorf("This(darwin) = %q", got)
	}
	if got := The("windows"); got != "the PC" {
		t.Errorf("The(windows) = %q", got)
	}
}

func TestInstallHintsFitThePlatform(t *testing.T) {
	if got := InstallCommand("darwin", "gh"); got != "brew install gh" {
		t.Errorf("darwin = %q, want a Homebrew command", got)
	}
	if got := InstallCommand("linux", "gh"); got != "" {
		t.Errorf("linux = %q, want none: a distro's package manager is not Admiral's to guess", got)
	}
	if got := InstallHint("darwin", "the GitHub CLI", "gh", "https://cli.github.com"); got != "Install the GitHub CLI (brew install gh)" {
		t.Errorf("darwin hint = %q", got)
	}
	if got := InstallHint("linux", "the GitHub CLI", "gh", "https://cli.github.com"); got != "Install the GitHub CLI (https://cli.github.com)" {
		t.Errorf("linux hint = %q", got)
	}
}
