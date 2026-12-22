package allowrules

// The PowerShell and Windows entries of the never list, and the one way it folds paths, on every platform.

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/permlog"
)

func TestPowerShellCmdletsAliasesAndWindowsProgramsAreRefused(t *testing.T) {
	for _, name := range []string{
		"Remove-Item", "del", "erase", "rd", "ri",
		"Invoke-WebRequest", "iwr",
		"Invoke-RestMethod", "irm",
		"Invoke-Expression", "iex",
		"Start-Process", "saps", "start",
		"Set-Content", "sc",
		"Set-ExecutionPolicy",
		"Get-Content", "gc", "Select-String", "sls", "Copy-Item", "cpi", "copy", "Move-Item", "mi", "move",
		"Out-File", "Add-Content", "Clear-Content", "New-Item", "ni", "Rename-Item", "rni", "Invoke-Command", "icm",
		"cmd", "wsl", "certutil", "bitsadmin", "reg", "schtasks", "icacls", "robocopy", "winget", "cmdkey",
		"REMOVE-ITEM", "reg.exe", "REG.EXE",
	} {
		t.Run(name, func(t *testing.T) {
			for _, p := range []Prompt{claude("a", "1", "Bash", name+" x"), copilotShell("a", "2", name), codex("a", "3", name+" x")} {
				refusedFor(t, p, "on the never list")
			}
		})
	}
}

func TestAWindowsSpellingOfAProgramIsTheProgram(t *testing.T) {
	for _, p := range []Prompt{
		codex("a", "1", "git.exe push origin main"),
		codex("a", "2", "GH.EXE pr merge 7"),
		codex("a", "3", "curl.exe -s x"),
		claude("a", "4", "Bash", "/c/Windows/System32/reg.exe add x"),
		claude("a", "5", "Bash", `'C:\Windows\System32\reg.exe' add x`),
		claude("a", "6", "Bash", `'C:\Windows\System32\REG.EXE' add:*`),
		claude("a", "7", "Bash", `'C:\Program Files\Git\bin\bash.exe' -c x`),
		claude("a", "8", "Bash", `'tools\pwsh' -File x`),
		copilotShell("a", "9", `'tools\reg.exe'`),
		claude("a", "10", "Bash", "git.exe --no-pager push"),
		claude("a", "11", "Bash", "git.exe branch -D old-work"),
		codex("a", "13", "npx.cmd cowsay"),
	} {
		t.Run(p.Call.Command+string(p.Call.Suggestions)+strings.Join(p.Call.Identifiers, " "), func(t *testing.T) {
			refusedFor(t, p, "on the never list")
		})
	}
	t.Run("git.exe log --output", func(t *testing.T) {
		refusedFor(t, codex("a", "12", "git.exe log --output=x"), "never list ("+NeverOutside+")")
	})
}

// A .exe on its own refuses nothing.
func TestAWindowsSpellingOfAnOrdinaryProgramIsStillProposed(t *testing.T) {
	for _, p := range []Prompt{codex("a", "1", "make.exe build"), codex("a", "2", "regctl list")} {
		if got, refused := Candidates([]Prompt{p}, nil, t.TempDir()); len(got) != 1 {
			t.Errorf("%s: candidates %v, refusals %+v, want it proposed", p.Call.Command, got, refused)
		}
	}
}

// Each path sits in a quoted word or a relative file rule, where only the marks can refuse it.
func TestAWindowsPathIsCaughtWhateverItsCaseOrSlash(t *testing.T) {
	for group, paths := range map[string][]string{
		NeverWiring: {
			`C:\w\.git\hooks\pre-commit`,
			`C:\w\.GIT\Hooks\pre-commit`,
			`C:\w\.git\hooks/pre-commit`,
			`.Git\HOOKS\pre-commit`,
			`C:\w\.git\config`,
			`C:\w\tools\profile.ps1`,
			`C:\Users\me\Documents\PowerShell\Modules\x.psm1`,
			`c:\users\me\DOCUMENTS\powershell\Modules\x.psm1`,
			`C:\Users\me\Documents\WindowsPowerShell\Modules\x.psm1`,
			`C:\Users\me\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\Startup\x.lnk`,
		},
		NeverSecret: {
			`C:\Users\me\.config\gh\config.yml`,
			`C:\Users\me\.Config\GCloud\configurations`,
			`C:\Users\me\AppData\Roaming\GitHub CLI\hosts.yml`,
			`C:/Users/me/AppData/Roaming/github cli/hosts.yml`,
		},
	} {
		for _, p := range paths {
			t.Run(p, func(t *testing.T) {
				refusedFor(t, claude("a", "1", "Bash", "mytool '"+p+"'"), "never list ("+group+")")
			})
		}
	}
}

func TestAFileRuleForAWindowsMarkIsRefused(t *testing.T) {
	for content, group := range map[string]string{
		"tools/Profile.ps1":                    NeverWiring,
		"Documents/PowerShell/**":              NeverWiring,
		"Documents/WindowsPowerShell/**":       NeverWiring,
		"Start Menu/Programs/Startup/**":       NeverWiring,
		`.git\hooks\pre-commit`:                NeverWiring,
		"AppData/Roaming/GitHub CLI/hosts.yml": NeverSecret,
	} {
		t.Run(content, func(t *testing.T) {
			refusedFor(t, claude("a", "1", "Edit", content), "never list ("+group+")")
		})
	}
	// Copilot's write names an absolute file, outside the worktree anyway, so the group shows the mark was seen.
	t.Run("a Copilot write", func(t *testing.T) {
		p := allowed("a", "1", "copilot", permlog.Call{Tool: "write", Kind: "write", Paths: []string{`/Users/me/widgets/.Git\Hooks\pre-commit`}})
		refusedFor(t, p, "never list ("+NeverWiring+")")
	})
}

// A backslash climbs out of the worktree as a slash does.
func TestAFileRuleThatLeavesTheWorktreeByBackslashIsRefused(t *testing.T) {
	for _, content := range []string{`..\x`, `a\..\..\x`, `\x`} {
		t.Run(content, func(t *testing.T) {
			refusedFor(t, claude("a", "1", "Edit", content), "never list ("+NeverOutside+")")
		})
	}
}

func TestADoubledSeparatorOrADotPartDoesNotHideAMark(t *testing.T) {
	for _, p := range []Prompt{
		claude("a", "1", "Bash", `mytool 'C:\\w\\.git\\hooks\\pre-commit'`),
		claude("a", "2", "Bash", "mytool .git//hooks/x"),
		claude("a", "3", "Bash", "mytool .git/./hooks/x"),
		claude("a", "4", "Edit", ".git//hooks/x"),
		claude("a", "5", "Edit", `.git\\hooks\x`),
	} {
		t.Run(string(p.Call.Suggestions), func(t *testing.T) {
			refusedFor(t, p, "never list ("+NeverWiring+")")
		})
	}
}

// A folder that only resembles a mark refuses nothing.
func TestAWindowsPathWithNoMarkIsStillProposed(t *testing.T) {
	for _, p := range []string{
		`C:\Users\me\src\app\main.go`,
		`C:\Users\me\Documents\notes.md`,
		`C:\Users\me\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\tool.lnk`,
	} {
		home := filepath.Join(t.TempDir(), "home")
		if got, refused := Candidates([]Prompt{claude("a", "1", "Bash", "mytool '"+p+"'")}, nil, home); len(got) != 1 {
			t.Errorf("%s: candidates %v, refusals %+v, want it proposed", p, got, refused)
		}
	}
}

// A rule edited into the store by hand has passed no check, so a running ship's prompt is judged again.
func TestAHandEditedWindowsRuleAnswersNothing(t *testing.T) {
	for _, id := range []string{"Remove-Item", "reg", "reg.exe", "iex"} {
		t.Run(id, func(t *testing.T) {
			p := shellPrompt([]string{"shell(make)", "shell(" + id + ")"}, "make")
			if _, ok := p.match(t); !ok {
				t.Fatal("the prompt did not match beside the never-listed rule")
			}
			if rule, ok := shellPrompt(p.rules, id).match(t); ok {
				t.Errorf("Match = %q, want no match", rule)
			}
		})
	}
}

func TestACommandSpelledWithExeIsAlsoJudgedAsItWouldRun(t *testing.T) {
	for _, c := range []struct{ identifier, harmless, refused string }{
		{"git.exe log", "git.exe log -5", "git.exe log --output=out.txt"},
		{"make.exe", "make.exe check", "make.exe --eval=x"},
	} {
		t.Run(c.refused, func(t *testing.T) {
			p := shellPrompt([]string{"shell(" + c.identifier + ")"}, c.identifier)
			p.permission["commandSegments"] = []any{segment(c.identifier, c.harmless)}
			if _, ok := p.match(t); !ok {
				t.Fatalf("%s did not match", c.harmless)
			}
			p.permission["commandSegments"] = []any{segment(c.identifier, c.refused)}
			if rule, ok := p.match(t); ok {
				t.Errorf("Match = %q, want no match", rule)
			}
		})
	}
}
