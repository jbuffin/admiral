package allowrules

// The Claude rule spellings, every-file globs and script suffixes refused on every platform.

import (
	"strings"
	"testing"
)

func TestADriveWithAColonAfterTwoSlashesIsRefusedAsNeverMatching(t *testing.T) {
	for tool, content := range map[string]string{
		"Edit":  "//C:/work/notes.md",
		"Read":  "//c:/work/**",
		"Write": "//D:/work/*.go",
	} {
		t.Run(content, func(t *testing.T) {
			refusedFor(t, claude("a", "1", tool, content), "Claude Code never matches")
		})
	}
}

func TestARelativeRuleWithABackslashIsRefusedAsNeverMatching(t *testing.T) {
	for tool, content := range map[string]string{
		"Edit":  `sub\**`,
		"Read":  `src\main.go`,
		"Write": `.\docs\notes.md`,
	} {
		t.Run(content, func(t *testing.T) {
			refusedFor(t, claude("a", "1", tool, content), "Claude Code never matches a backslash in a relative rule")
		})
	}
}

// The never list speaks first, so a marked path keeps its group.
func TestARuleThatNeverMatchesKeepsItsNeverListReason(t *testing.T) {
	for content, group := range map[string]string{
		"//C:/Users/me/.ssh/config": NeverSecret,
		"//c:/work/.git/hooks/x":    NeverWiring,
	} {
		t.Run(content, func(t *testing.T) {
			refusedFor(t, claude("a", "1", "Edit", content), "never list ("+group+")")
		})
	}
}

func TestEveryFileSpelledAnotherWayIsRefused(t *testing.T) {
	for _, content := range []string{".//**", ".//*", "**/*", "./**/*", "***", "?*", "**/?*", "** "} {
		t.Run(content, func(t *testing.T) {
			refusedFor(t, claude("a", "1", "Edit", content), "it would allow every file")
		})
	}
}

// A glob that skips the top-level files may be proposed or refused, but not for a reason that is untrue of it.
func TestAGlobThatSkipsTopLevelFilesIsNotSaidToAllowEveryFile(t *testing.T) {
	for _, content := range []string{"*/*", "*/**"} {
		_, refused := Candidates([]Prompt{claude("a", "1", "Edit", content)}, nil, home)
		for _, r := range refused {
			if r.Reason == "it would allow every file" {
				t.Errorf("%s: refused as allowing every file", content)
			}
		}
	}
}

func TestAColonDriveRefusalNamesTheRulesOwnDrive(t *testing.T) {
	for content, want := range map[string]string{"//C:/work/notes.md": "//c/", "//D:/work/notes.md": "//d/"} {
		_, refused := Candidates([]Prompt{claude("a", "1", "Edit", content)}, nil, home)
		if len(refused) != 1 || !strings.Contains(strings.ToLower(refused[0].Reason), want) {
			t.Errorf("%s: refusals %+v, want one naming %s", content, refused, want)
		}
	}
}

func TestAGlobOverSomeFilesIsStillProposed(t *testing.T) {
	for _, content := range []string{"src/**", "**/*.go", "src/**/*"} {
		if got, refused := Candidates([]Prompt{claude("a", "1", "Edit", content)}, nil, home); len(got) != 1 {
			t.Errorf("%s: candidates %v, refusals %+v, want it proposed", content, got, refused)
		}
	}
}

func TestAPowerShellScriptSpellingOfAProgramIsTheProgram(t *testing.T) {
	for name, p := range map[string]Prompt{
		"git.ps1 push": codex("a", "1", "git.ps1 push origin main"),
		"npm.ps1":      codex("a", "2", "npm.ps1 publish"),
		"npx.PS1":      claude("a", "3", "Bash", "npx.PS1 cowsay"),
		"by path":      claude("a", "4", "Bash", `'C:\tools\npm.ps1' publish`),
		"copilot":      copilotShell("a", "5", "npx.ps1"),
	} {
		t.Run(name, func(t *testing.T) {
			refusedFor(t, p, "on the never list")
		})
	}
}

func TestAnOrdinaryPowerShellScriptIsStillProposed(t *testing.T) {
	if got, refused := Candidates([]Prompt{codex("a", "1", "build.ps1 release")}, nil, home); len(got) != 1 {
		t.Errorf("candidates %v, refusals %+v, want it proposed", got, refused)
	}
}
