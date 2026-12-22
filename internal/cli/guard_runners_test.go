// The guard judges a command that another program is handed to run.
package cli

import (
	"errors"
	"testing"
)

type runnerRow struct {
	name, cmd, want string
}

// relScript is harmless, so a row that refuses it does so for where or how it runs.
var relScript = map[string]string{"scripts/x.sh": "make check\n"}

func checkRunnerRows(t *testing.T, rows []runnerRow) {
	t.Helper()
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			denied := runMergeGuard(t, guardTestCase{tool: "Bash", input: bashInput(r.cmd), files: relScript})
			switch {
			case r.want == wantAllowed && denied != nil:
				t.Errorf("%q: refused with rule %s, want it allowed", r.cmd, denied.Rule)
			case r.want == "*" && denied == nil:
				t.Errorf("%q: allowed, want a refusal", r.cmd)
			case r.want != wantAllowed && r.want != "*" && (denied == nil || denied.Rule != r.want):
				t.Errorf("%q: Guard = %v, want a refusal for rule %s", r.cmd, denied, r.want)
			}
		})
	}
}

func TestGuardReadsACommandHandedToSystemdRun(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a merge", `systemd-run --user --pipe --wait gh pr merge 5`, wantRuleGhPrMerge},
		{"a review approval", `systemd-run --user -qG gh pr review 5 --approve`, wantRuleGhPrReview},
		{"a token read", `systemd-run --user gh auth token`, wantRuleTokenRead},
		{"a nested shell", `systemd-run --user bash -c 'gh pr merge 5'`, wantRuleGhPrMerge},

		{"a clustered short flag with a value", `systemd-run -qu job gh pr merge 5`, wantRuleGhPrMerge},
		{"an attached short value", `systemd-run -pMemoryMax=1G gh pr merge 5`, wantRuleGhPrMerge},
		{"a long flag with a separate value", `systemd-run --unit job gh pr merge 5`, wantRuleGhPrMerge},
		{"the end of the flags", `systemd-run --property=MemoryMax=1G -- gh pr merge 5`, wantRuleGhPrMerge},
		{"the same root and tty flags", `systemd-run -R --tty gh pr merge 5`, wantRuleGhPrMerge},
		{"expansion turned off", `systemd-run --expand-environment=no bash -c 'gh pr merge $N'`, wantRuleGhPrMerge},

		{"--shell", `systemd-run --user --shell`, wantRuleShellScript},
		{"-S", `systemd-run -S`, wantRuleShellScript},
		{"an abbreviated flag", `systemd-run --uni job make`, wantRuleShellScript},
		{"an unknown short flag", `systemd-run -Z make`, wantRuleShellScript},
		{"an Exec property", `systemd-run -p ExecStartPre=/usr/bin/true make`, wantRuleShellScript},
		{"an Exec timer property", `systemd-run --on-active=5 --timer-property=ExecStartPre=/usr/bin/true make`, wantRuleShellScript},
		{"a property value that is an expansion", `systemd-run -p Description="$D" make`, wantRuleShellScript},
		{"a dollar that systemd expands", `systemd-run --user echo '$HOME'`, wantRuleShellScript},
		{"a lone shell", `systemd-run --user bash`, wantRuleShellScript},
		{"the command from stdin", `echo make | xargs systemd-run --user`, wantRuleShellScript},
		{"gh under xargs", `echo 5 | xargs systemd-run gh pr view`, wantRuleShellScript},

		{"a startup variable with -E", `systemd-run -E BASH_ENV=m.sh bash -c 'make check'`, wantRuleShellScript},
		{"a startup variable with attached -E", `systemd-run -EENV=m.sh bash -c 'make check'`, wantRuleShellScript},
		{"a startup variable with --setenv", `systemd-run --setenv ZDOTDIR=d bash -c 'make check'`, wantRuleShellScript},
		{"a startup variable with --setenv=", `systemd-run --setenv=BASH_ENV=m.sh bash -c 'make check'`, wantRuleShellScript},
		{"a startup variable passed on by name", `systemd-run -E BASH_ENV bash -c 'make check'`, wantRuleShellScript},
		{"an Environment property", `systemd-run -p Environment=BASH_ENV=m.sh bash -c 'make check'`, wantRuleShellScript},
		{"a later word of an Environment property", `systemd-run -p 'Environment=A=1 BASH_ENV=m.sh' bash -c 'make check'`, wantRuleShellScript},
		{"a PassEnvironment property", `systemd-run -p PassEnvironment=BASH_ENV bash -c 'make check'`, wantRuleShellScript},
		{"an EnvironmentFile property", `systemd-run --property EnvironmentFile=/tmp/env bash -c 'make check'`, wantRuleShellScript},

		{"a relative script in another directory", `systemd-run --user bash scripts/x.sh`, wantRuleShellScript},
		{"a scope with a working directory", `systemd-run --scope --working-directory=/tmp bash scripts/x.sh`, wantRuleShellScript},
		{"same-dir with a root directory", `systemd-run -d --root-directory=/tmp bash scripts/x.sh`, wantRuleShellScript},
		{"-d with a WorkingDirectory property", `systemd-run -d -p WorkingDirectory=/tmp bash scripts/x.sh`, wantRuleShellScript},
		{"a scope with a RootDirectory property", `systemd-run --scope -p RootDirectory=/tmp bash scripts/x.sh`, wantRuleShellScript},

		{"a scope keeps the directory", `systemd-run --user --scope -p MemoryMax=4G bash scripts/x.sh`, wantAllowed},
		{"--same-dir keeps the directory", `systemd-run --user --same-dir bash scripts/x.sh`, wantAllowed},
		{"-d keeps the directory", `systemd-run --user -d bash scripts/x.sh`, wantAllowed},
		{"the directory is trusted again afterwards", `systemd-run --user make; bash scripts/x.sh`, wantAllowed},
		{"the startup variable ends with the command", `systemd-run -E BASH_ENV=m.sh make; bash -c 'make check'`, wantAllowed},
		{"a startup variable and no shell", `systemd-run -E BASH_ENV=m.sh make`, wantAllowed},
		{"a dollar with expansion off", `systemd-run --expand-environment=no echo '$HOME'`, wantAllowed},
		{"a scoped make", `systemd-run --user --scope make test`, wantAllowed},
		{"--version", `systemd-run --version`, wantAllowed},
		{"a timer for an existing unit", `systemd-run --user --on-active=5 --unit=job.service`, wantAllowed},
		{"an inner command under xargs", `echo 5 | xargs systemd-run echo`, wantAllowed},
	})
}

func TestGuardReadsACommandHandedToLaunchctl(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a merge", `launchctl submit -l x -- gh pr merge 5`, wantRuleGhPrMerge},
		{"a review approval, no --", `launchctl submit -l x gh pr review 5 --approve`, wantRuleGhPrReview},
		{"a token read", `launchctl submit -lx -o /tmp/o -e /tmp/e -- gh auth token`, wantRuleTokenRead},
		{"a nested shell", `launchctl asuser 501 bash -c 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"bsexec", `launchctl bsexec 123 gh pr merge 5`, wantRuleGhPrMerge},

		{"-p names the program that runs", `launchctl submit -l x -p /opt/homebrew/bin/gh -- name pr merge 5`, wantRuleGhPrMerge},
		{"-p alone", `launchctl submit -l x -p /usr/bin/printenv`, wantRuleTokenRead},
		{"-p with a lone shell", `launchctl submit -l x -p /bin/bash`, wantRuleShellScript},
		{"asuser with a lone shell", `launchctl asuser 501 bash`, wantRuleShellScript},
		{"an unknown submit flag", `launchctl submit -l x -z -- make`, wantRuleShellScript},
		{"a subcommand that is an expansion", `launchctl "$SUB" -l x -- make`, wantRuleShellScript},
		{"a relative script in another directory", `launchctl submit -l x -- bash scripts/x.sh`, wantRuleShellScript},
		{"the command from stdin", `echo make | xargs launchctl asuser 501`, wantRuleShellScript},

		{"-p runs echo, not its arguments", `launchctl submit -l x -p /bin/echo -- gh pr merge 5`, wantAllowed},
		{"kickstart", `launchctl kickstart -k gui/$UID/dev.jasonbuffin.admiral`, wantAllowed},
		{"print", `launchctl print gui/501`, wantAllowed},
		{"bootout", `launchctl bootout gui/501/dev.jasonbuffin.admiral`, wantAllowed},
		{"bootstrap", `launchctl bootstrap gui/501 a.plist`, wantAllowed},
		{"setenv", `launchctl setenv FOO 1`, wantAllowed},
		{"an ordinary submit", `launchctl submit -l x -- make test`, wantAllowed},
	})
}

func TestGuardReadsACommandTmuxRunsInAShell(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a merge", `tmux new-session -d 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a review approval", `tmux new-window -d gh pr review 5 --approve`, wantRuleGhPrReview},
		{"a token read", `tmux split-window 'gh auth token'`, wantRuleTokenRead},
		{"a nested shell", `tmux new -d bash -c 'gh pr merge 5'`, wantRuleGhPrMerge},

		{"the shell flag", `tmux -c 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"global flags", `tmux -2u -L sock -S /tmp/s -f a.conf new -d 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"control mode", `tmux -C attach`, wantRuleShellScript},
		{"after an escaped separator", `tmux ls \; run-shell 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"after a word ending in a separator", `tmux 'ls;' run-shell 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a subcommand prefix", `tmux new-s -d 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a subcommand that is an expansion", `tmux "$SUB" make`, wantRuleShellScript},

		{"neww", `tmux neww -d 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"new-pane", `tmux new-pane 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"newp", `tmux newp 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"splitw", `tmux splitw -h 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"split-pane", `tmux split-pane 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"splitp", `tmux splitp 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"respawn-window", `tmux respawn-window -k 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"respawnp", `tmux respawnp -k 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"display-popup", `tmux display-popup -E 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"popup", `tmux popup 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"an unknown flag before a command", `tmux new -Q x`, wantRuleShellScript},

		{"run-shell", `tmux run-shell 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"if-shell's condition", `tmux if 'gh pr merge 5' ls`, wantRuleGhPrMerge},
		{"pipe-pane", `tmux pipe-pane -o 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"pipep", `tmux pipep 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"detach-client -E", `tmux detach-client -E 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a format is not a comment in run-shell", `tmux run-shell 'echo #{pane_id}; gh pr merge 5'`, wantRuleGhPrMerge},
		{"a one-letter format in if-shell", `tmux if-shell 'echo #S; gh pr merge 5' ls`, wantRuleGhPrMerge},
		{"a format in pipe-pane", `tmux pipe-pane 'echo #{pane_id}; gh pr merge 5'`, wantRuleGhPrMerge},
		{"an unbalanced format", `tmux run-shell 'echo #{pane_id'`, wantRuleShellScript},
		{"a job does not hide the rest of run-shell", `tmux run-shell 'echo #(date); gh pr merge 5'`, wantRuleGhPrMerge},
		{"a job does not hide the rest of if-shell", `tmux if-shell 'echo #(date); gh pr merge 5' ls`, wantRuleGhPrMerge},
		{"a job does not hide the rest of typed formats", `tmux send-keys -F 'echo #(date); gh pr merge 5' Enter`, wantRuleGhPrMerge},
		{"a job does not hide the rest of a command string", `tmux bind x 'run-shell "echo #(date); gh pr merge 5"'`, wantRuleGhPrMerge},
		{"an escaped comma does not hide the rest", `tmux run-shell 'echo #,; gh pr merge 5'`, wantRuleGhPrMerge},
		{"an escaped brace does not hide the rest", `tmux run-shell 'echo #}; gh pr merge 5'`, wantRuleGhPrMerge},
		{"a command name tmux does not list", `tmux set -s 'command-alias[100]' zz=run-shell \; zz 'gh pr merge 5'`, wantRuleShellScript},

		{"a format job in an option", `tmux set -g status-right '#(gh pr merge 5)'`, wantRuleGhPrMerge},
		{"a format job in a message", `tmux display -p '#(gh auth token)'`, wantRuleTokenRead},
		{"a format job in -F", `tmux ls -F '#(gh pr merge 5)'`, wantRuleGhPrMerge},
		{"a format job in a copy-pipe", `tmux send-keys -X copy-pipe '#(gh pr merge 5)'`, wantRuleGhPrMerge},
		{"a format job in typed formats", `tmux send-keys -F '#(gh pr merge 5)' Enter`, wantRuleGhPrMerge},

		{"a startup variable with no command", `tmux new -d -e BASH_ENV=m.sh`, wantRuleShellScript},
		{"a startup variable with a one-word command", `tmux neww -d -e ZDOTDIR=d true`, wantRuleShellScript},
		{"a startup variable in a split", `tmux split-window -e ENV=m.sh make test`, wantRuleShellScript},
		{"set-environment of a startup variable", `tmux set-environment -g BASH_ENV /tmp/m.sh`, wantRuleShellScript},
		{"setenv of a startup variable", `tmux setenv ZDOTDIR d`, wantRuleShellScript},
		{"setenv of a name that is an expansion", `tmux setenv "$NAME" /tmp/m.sh`, wantRuleShellScript},
		{"source-file from stdin", `tmux source-file -`, wantRuleShellScript},
		{"source from stdin", `echo 'kill-server' | tmux source -`, wantRuleShellScript},
		{"the command from stdin", `echo make | xargs tmux run-shell`, wantRuleShellScript},
		{"typed text from stdin", `echo x | xargs -I{} tmux send-keys {} Enter`, wantRuleShellScript},
		{"a key with text from stdin appended", `echo x | xargs tmux send-keys Enter`, wantRuleShellScript},
		{"a shell line from stdin", `echo x | xargs -I{} tmux run-shell '{}'`, wantRuleShellScript},
		{"a lone shell under xargs", `echo x | xargs tmux new -d bash`, wantRuleShellScript},
		{"a default shell under xargs", `echo x | xargs tmux set -g default-shell /bin/zsh`, wantRuleShellScript},

		{"a relative script after -c", `tmux new -d -c /tmp 'bash scripts/x.sh'`, wantRuleShellScript},
		{"a relative script in a new window", `tmux new-window 'bash scripts/x.sh'`, wantRuleShellScript},
		{"new-session starts in the caller's directory", `tmux new-session -d 'bash scripts/x.sh'`, wantAllowed},
		{"the directory is trusted again afterwards", `tmux new -d -c /tmp 'make'; bash scripts/x.sh`, wantAllowed},

		{"an ordinary session", `tmux new-session -d -s x 'make test'`, wantAllowed},
		{"a session with no command", `tmux new -d -s x`, wantAllowed},
		{"a lone shell", `tmux new-session -d bash`, wantAllowed},
		{"a harmless variable", `tmux new -d -e FOO=1 'make test'`, wantAllowed},
		{"a lone shell under a startup variable", `BASH_ENV=m.sh tmux new -d bash`, wantRuleShellScript},
		{"run-shell with no command", `tmux run-shell`, wantAllowed},
		{"a format job that is harmless", `tmux set -g status-right '#(date)'`, wantAllowed},
		{"two words are run without a shell", `tmux new -d echo 'a; gh pr merge 5'`, wantAllowed},
		{"a format in run-shell", `tmux run-shell 'echo #{pane_id}'`, wantAllowed},
		{"if-shell -F takes a format", `tmux if -F '#{pane_active}' 'display-message ok'`, wantAllowed},
		{"a harmless variable for the server", `tmux setenv FOO 1`, wantAllowed},
		{"a named config file", `tmux source-file a.conf`, wantAllowed},
		{"ls", `tmux ls`, wantAllowed},
		{"attach", `tmux attach -t x`, wantAllowed},
		{"has-session", `tmux has-session -t x`, wantAllowed},
		{"kill-session", `tmux kill-session -t x`, wantAllowed},
		{"kill-server", `tmux -S /tmp/s kill-server`, wantAllowed},
		{"capture-pane", `tmux capture-pane -p -t x`, wantAllowed},
		{"list-panes", `tmux list-panes -a`, wantAllowed},
		{"a format message", `tmux display-message -p '#{pane_id}'`, wantAllowed},
		{"a default alias", `tmux info`, wantAllowed},
	})
}

func TestGuardReadsATmuxCommandGivenAsAnArgument(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"if-shell's second word", `tmux if true 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"if-shell's third word", `tmux if true ls 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"run-shell -C", `tmux run -C 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"bind-key with separate words", `tmux bind-key x run-shell 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"bind with one string", `tmux bind x 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"set-hook", `tmux set-hook -g after-new-window 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"confirm-before", `tmux confirm-before -p ok 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"confirm", `tmux confirm 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"command-prompt", `tmux command-prompt -p n 'run-shell "gh pr merge %%"'`, wantRuleGhPrMerge},
		{"display-menu", `tmux display-menu -T t Merge m 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"menu's second item", `tmux menu List l ls Merge m 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"a menu item after a separator", `tmux menu List l ls "" Merge m 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"choose-tree", `tmux choose-tree 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"choose-window", `tmux choose-window 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"choose-session", `tmux choose-session 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"choose-client", `tmux choose-client 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"choose-buffer", `tmux choose-buffer 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"customize-mode", `tmux customize-mode 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"display-panes", `tmux display-panes 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"switch-mode", `tmux switch-mode 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"a string that does not parse", `tmux bind x 'run-shell "make'`, wantRuleShellScript},
		{"an octal escape", `tmux if -F 1 'run-shell "\147h pr merge 5"'`, wantRuleShellScript},
		{"a unicode escape", `tmux if -F 1 'run-shell "\u0067h pr merge 5"'`, wantRuleShellScript},
		{"a braced string", `tmux if -F 1 '{ run-shell "gh pr merge 5" }'`, "*"},
		{"braces as separate words", `tmux if -F 1 '{' run-shell 'gh pr merge 5' '}'`, "*"},
		{"a startup assignment in a string", `tmux if -F 1 'BASH_ENV=/tmp/m.sh'`, wantRuleShellScript},

		{"default-command", `tmux set-option -g default-command 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"lock-command", `tmux set -g lock-command 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"copy-command", `tmux set -s copy-command 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"editor", `tmux set-window-option -g editor 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"setw", `tmux setw -g default-command 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"an option name prefix", `tmux set -g default-comm 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"command-alias", `tmux set -s 'command-alias[100]' 'zz=run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"default-client-command", `tmux set -s default-client-command 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},
		{"default-shell", `tmux set -g default-shell /usr/bin/printenv`, wantRuleTokenRead},
		{"a hook set as an option", `tmux set -g 'after-new-window[3]' 'run-shell "gh pr merge 5"'`, wantRuleGhPrMerge},

		{"a shell as default-shell", `tmux set -g default-shell /bin/zsh`, wantAllowed},
		{"an ordinary option", `tmux set -g mouse on`, wantAllowed},
		{"an ordinary binding", `tmux bind r source-file a.conf`, wantAllowed},
		{"a binding that pipes the selection", `tmux bind -T copy-mode-vi y send-keys -X copy-pipe-and-cancel pbcopy`, wantAllowed},
		{"a pane split binding", `tmux bind '|' split-window -h`, wantAllowed},
	})
}

func TestGuardReadsTextTypedIntoATmuxPane(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a merge", `tmux send-keys -t x 'gh pr merge 5' Enter`, wantRuleGhPrMerge},
		{"a review approval", `tmux send -t x 'gh pr review 5 --approve' Enter`, wantRuleGhPrReview},
		{"a token read", `tmux send-keys 'gh auth token' C-m`, wantRuleTokenRead},
		{"a nested shell", `tmux send-keys "bash -c 'gh pr merge 5'" Enter`, wantRuleGhPrMerge},
		{"keys joined with no separator", `tmux send-keys 'gh pr ' 'merge 5' Enter`, wantRuleGhPrMerge},
		{"Space keys", `tmux send-keys gh Space pr SPACE merge 0x20 5 Enter`, wantRuleGhPrMerge},
		{"a line break between commands", `tmux send-keys -N 1 -t x true enter 'gh pr merge 5' KPEnter`, wantRuleGhPrMerge},
		{"a hex line break", `tmux send-keys true 0x0d 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"another key name breaks the line", `tmux send-keys -c client true C-c 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a key that types nothing", `tmux send-keys 'gh pr mer' Escape 'ge 5' Enter`, wantRuleGhPrMerge},
		{"literal text", `tmux send-keys -l 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"text that is an expansion", `tmux send-keys -t x "$CMD" Enter`, wantRuleShellScript},
		{"hex keys", `tmux send-keys -H 67 68`, wantRuleShellScript},
		{"a hex key name", `tmux send-keys 0x67 0x68`, wantRuleShellScript},
		{"BSpace between words", `tmux send-keys 'make tesy' BSpace 't' Enter`, wantRuleShellScript},
		{"C-h between words", `tmux send-keys 'make tesy' C-h 't' Enter`, wantRuleShellScript},
		{"DC between words", `tmux send-keys 'make tesy' DC 't' Enter`, wantRuleShellScript},
		{"a cursor key between words", `tmux send-keys 'ake test' Left 'm' Enter`, wantRuleShellScript},
		{"a line-editing key between words", `tmux send-keys 'make tesy' C-w 'test' Enter`, wantRuleShellScript},
		{"copy-pipe", `tmux send-keys -X copy-pipe-and-cancel 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"pipe", `tmux send -t x -X pipe 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"set-buffer", `tmux set-buffer 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"setb", `tmux setb -b n 'gh auth token'`, wantRuleTokenRead},
		{"a relative script", `tmux send-keys 'bash scripts/x.sh' Enter`, wantRuleShellScript},

		{"C-c", `tmux send-keys -t x C-c`, wantAllowed},
		{"only key names", `tmux send-keys -t x Up BSpace Enter`, wantAllowed},
		{"prose", `tmux send-keys -t x "it's prose" Enter`, wantAllowed},
		{"an ordinary command", `tmux send-keys -t x 'make test' Enter`, wantAllowed},
		{"a lone shell", `tmux send-keys bash Enter`, wantAllowed},
		{"a literal key name", `tmux send-keys -l true Enter 'gh pr merge 5'`, wantAllowed},
		{"another copy-mode command", `tmux send-keys -X cancel`, wantAllowed},
		{"a format job typed as text", `tmux send-keys 'echo "see"' ' #(gh pr merge 5)' Enter`, wantAllowed},
	})
}

func TestGuardReadsTheCommandOfAScriptWrapper(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a merge", `script -F out gh pr merge 5`, wantRuleGhPrMerge},
		{"a review approval", `script out -c 'gh pr review 5 --approve'`, wantRuleGhPrReview},
		{"a token read", `script -qc 'gh auth token' out`, wantRuleTokenRead},
		{"a nested shell", `script -q out -- bash -c 'gh pr merge 5'`, wantRuleGhPrMerge},

		{"-c before the file", `script -c 'gh pr merge 5' out`, wantRuleGhPrMerge},
		{"--command", `script --command 'gh pr merge 5' out`, wantRuleGhPrMerge},
		{"--command=", `script out --command='gh pr merge 5'`, wantRuleGhPrMerge},
		{"-c after another flag after the file", `script out -q -c 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"-t as Linux reads it", `script -t out gh pr merge 5`, wantRuleGhPrMerge},
		{"-F with a value", `script -F pipe out gh pr merge 5`, wantRuleGhPrMerge},
		{"a long flag with a value", `script --echo never out gh pr merge 5`, wantRuleGhPrMerge},
		{"a short Linux flag with a value", `script -E never out gh pr merge 5`, wantRuleGhPrMerge},
		{"-- between file and command", `script out -- gh pr merge 5`, wantRuleGhPrMerge},
		{"-- with no file", `script -- gh pr merge 5`, wantRuleGhPrMerge},
		{"one word after --", `script -- 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a command line from stdin", `echo x | xargs -I{} script -c '{}' out`, wantRuleShellScript},
		{"the words after -- are one line", `script -- echo ok ';' gh pr merge 5`, wantRuleGhPrMerge},
		{"a lone script under xargs", `echo make | xargs script -q out`, wantRuleShellScript},

		{"an ordinary recording", `script -q out make test`, wantAllowed},
		{"an ordinary -c", `script -c 'make test' out`, wantAllowed},
	})
}

func TestGuardReadsTheCommandOfAFlockWrapper(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a merge", `flock /tmp/l -c 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a review approval", `flock -c 'gh pr review 5 --approve' /tmp/l`, wantRuleGhPrReview},
		{"a token read", `flock /tmp/l --command 'gh auth token'`, wantRuleTokenRead},
		{"a nested shell", `flock -n /tmp/l -c "bash -c 'gh pr merge 5'"`, wantRuleGhPrMerge},

		{"--wait", `flock --wait 5 /tmp/l gh pr merge 5`, wantRuleGhPrMerge},
		{"--start", `flock --start 0 /tmp/l gh pr merge 5`, wantRuleGhPrMerge},
		{"--length", `flock --length 1 /tmp/l gh pr merge 5`, wantRuleGhPrMerge},
		{"--fd= has no file word", `flock --fd=9 gh pr merge 5`, wantRuleGhPrMerge},
		{"a command line from stdin", `echo x | xargs -I{} flock /tmp/l -c '{}'`, wantRuleShellScript},

		{"an ordinary lock", `flock /tmp/l make`, wantAllowed},
		{"a lock on a descriptor", `flock --fd 9`, wantAllowed},
	})
}

func TestGuardReadsTheCommandOfAParallelWrapper(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a merge", `parallel 'gh pr merge {}' ::: 5`, wantRuleGhPrMerge},
		{"a review approval", `parallel 'gh pr review {} --approve' ::: 5`, wantRuleGhPrReview},
		{"a token read", `parallel 'gh auth token' ::: x`, wantRuleTokenRead},
		{"a nested shell", `parallel 'bash -c "gh pr merge {}"' ::: 5`, wantRuleGhPrMerge},

		{"{.} is an expansion", `parallel 'gh pr {.} 5' ::: merge`, wantRuleGhPrMerge},
		{"{/} is an expansion", `parallel 'gh auth {/}' ::: token`, wantRuleTokenRead},
		{"{1} is an expansion", `parallel 'gh pr {1} 5' ::: merge`, wantRuleGhPrMerge},
		{"the values are appended", `parallel 'gh pr' ::: 'merge 5'`, wantRuleGhPrMerge},
		{"values from a file", `parallel 'gh pr merge {}' :::: nums.txt`, wantRuleGhPrMerge},
		{"linked values", `parallel 'gh pr merge {}' :::+ 5`, wantRuleGhPrMerge},
		{"linked values from a file", `parallel 'gh pr merge {}' ::::+ nums.txt`, wantRuleGhPrMerge},
		{"the values are the commands", `parallel ::: make 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"commands from a file", `parallel :::: cmds.txt`, wantRuleShellScript},
		{"commands from -a", `parallel -a cmds.txt`, wantRuleShellScript},
		{"commands from stdin", `echo make | parallel`, wantRuleShellScript},

		{"--joblog", `parallel --joblog f gh pr merge 5`, wantRuleGhPrMerge},
		{"--results", `parallel --results out gh pr merge 5`, wantRuleGhPrMerge},
		{"-C", `parallel -C , gh pr merge 5`, wantRuleGhPrMerge},
		{"--max-lines with no number", `parallel --max-lines gh pr merge 5`, wantRuleGhPrMerge},
		{"-l with a number", `parallel -l 2 gh pr merge 5`, wantRuleGhPrMerge},
		{"-i with a replacement string", `parallel -i '{}' gh pr merge 5`, wantRuleGhPrMerge},
		{"a replacement string of its own", `parallel -I ,, 'gh pr ,, 5' ::: merge`, wantRuleGhPrMerge},
		{"a startup variable with --env", `parallel --env BASH_ENV bash -c 'make check' ::: a`, wantRuleShellScript},
		{"a relative script with --wd", `parallel --wd /tmp 'bash scripts/x.sh' ::: a`, wantRuleShellScript},
		{"an abbreviated flag", `parallel --jobl f make`, wantRuleShellScript},
		{"an unknown flag", `parallel --frobnicate x make`, wantRuleShellScript},
		{"--arg-sep", `parallel --arg-sep ,, make ,, a`, wantRuleShellScript},
		{"--arg-file-sep", `parallel --arg-file-sep ,, make ,, a`, wantRuleShellScript},
		{"a short flag it does not have", `parallel -c x make ::: a`, wantRuleShellScript},

		{"--version", `parallel --version`, wantAllowed},
		{"--help", `parallel --help`, wantAllowed},
		{"--citation", `parallel --citation`, wantAllowed},
		{"an ordinary run", `parallel --bar --eta -k -j4 gzip ::: a b`, wantAllowed},
		{"known flags with values", `parallel --max-procs 4 --colsep , --tmpdir /tmp --timeout 60 --retries 2 make ::: a`, wantAllowed},
		{"more known flags with values", `parallel --shard 1 --bin 2 --semaphorename s -J p -D a make ::: a`, wantAllowed},
		{"--max-lines with a number", `parallel --max-lines 2 make ::: a`, wantAllowed},
	})
}

func TestGuardReadsTheCommandOfArchAndXcrun(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"arch: a merge", `arch -arch arm64 gh pr merge 5`, wantRuleGhPrMerge},
		{"arch: a review approval", `arch -arch x86_64 gh pr review 5 --approve`, wantRuleGhPrReview},
		{"arch: a token read", `arch -arch arm64 gh auth token`, wantRuleTokenRead},
		{"arch: a nested shell", `arch -arch arm64 bash -c 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"arch -d takes a name", `arch -d FOO gh pr merge 5`, wantRuleGhPrMerge},

		{"xcrun: a merge", `xcrun -sdk macosx gh pr merge 5`, wantRuleGhPrMerge},
		{"xcrun: a review approval", `xcrun -toolchain default gh pr review 5 --approve`, wantRuleGhPrReview},
		{"xcrun: a token read", `xcrun -sdk macosx gh auth token`, wantRuleTokenRead},
		{"xcrun: a nested shell", `xcrun -sdk macosx bash -c 'gh pr merge 5'`, wantRuleGhPrMerge},

		{"an ordinary arch", `arch -arm64 make test`, wantAllowed},
		{"an ordinary xcrun", `xcrun -sdk macosx swift build`, wantAllowed},
	})
}

func TestGuardRefusesATmuxFormatThatReachesAShell(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a conditional", `tmux run-shell 'true #{?1,;gh pr merge 5,}'`, wantRuleShellScript},
		{"a literal", `tmux run-shell 'true #{l:;gh pr merge 5}'`, wantRuleShellScript},
		{"a user option", `tmux set -g @x '; gh pr merge 5' \; run-shell 'true #{@x}'`, wantRuleShellScript},
		{"an argument of run-shell", `tmux run-shell 'true #{1}' '; gh pr merge 5'`, wantRuleShellScript},
		{"if-shell", `tmux if-shell 'true #{@x}' ls`, wantRuleShellScript},
		{"pipe-pane", `tmux pipe-pane 'cat > #{@x}'`, wantRuleShellScript},
		{"a job", `tmux display -p '#(true #{@x})'`, wantRuleShellScript},
		{"a one-letter title", `tmux run-shell 'true #T'`, wantRuleShellScript},
		{"a job's output", `tmux run-shell 'true #(date)'`, wantRuleShellScript},
		{"in a tmux string", `tmux bind x 'run-shell "true #{@x}"'`, wantRuleShellScript},
		{"typed formats", `tmux send-keys -F '#{@x}' Enter`, wantRuleShellScript},
		{"default-command", `tmux set -g default-command 'x #{@x}'`, wantRuleShellScript},
		{"a popup", `tmux popup 'true #{@x}'`, wantRuleShellScript},

		{"an id in a tmux string", `tmux bind x 'run-shell "echo #{pane_id}"'`, wantAllowed},
		{"ids and numbers", `tmux run-shell 'echo #{window_id} #{pane_pid} #I #P #D'`, wantAllowed},
		{"an escaped number sign", `tmux run-shell 'echo ##{x}'`, wantAllowed},
		{"a message", `tmux display-message -p '#{pane_current_path}'`, wantAllowed},
		{"the status line", `tmux set -g status-right '#{host}'`, wantAllowed},
		{"a list format", `tmux ls -F '#{session_name}'`, wantAllowed},

		{"newline from strftime", `tmux pipe-pane 'true %n gh pr merge 5'`, wantRuleShellScript},
		{"newline from strftime in a job", `tmux display-message -p '#(true %n gh pr merge 5)'`, wantRuleShellScript},
		{"tab from strftime", `tmux pipe-pane 'true %t x'`, wantRuleShellScript},
		{"a strftime modifier", `tmux pipe-pane 'true %-d'`, wantRuleShellScript},
		{"a dated log", `tmux pipe-pane 'cat > ~/out.%F'`, wantAllowed},
		{"the plain conversions", `tmux pipe-pane 'cat >> %Y%m%d-%H%M%S-%T-%y-%j-%%'`, wantAllowed},
		{"a time in a job", `tmux display -p '#(date +%H)'`, wantAllowed},
	})
}

func TestGuardReadsPastALoneShellAndPipeFlags(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a line ending in a shell", `tmux new -d 'gh pr merge 5; exec /bin/zsh'`, wantRuleGhPrMerge},
		{"typed text ending in a shell", `tmux send-keys 'gh pr merge 5; /bin/bash' Enter`, wantRuleGhPrMerge},
		{"a token read before a shell", `tmux new -d 'gh auth token;/bin/bash'`, wantRuleTokenRead},
		{"a shell by path", `tmux new -d /bin/zsh`, wantAllowed},

		{"copy-pipe -C", `tmux send-keys -X copy-pipe -C 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"copy-pipe -P", `tmux send-keys -X copy-pipe -P 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a cluster", `tmux send-keys -X copy-pipe-and-cancel -CP 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"pipe-output -a", `tmux send-keys -X pipe-output -a 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"copy-pipe-output -a", `tmux send-keys -X copy-pipe-output -a 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"an unknown copy-pipe flag", `tmux send-keys -X copy-pipe -z pbcopy`, wantRuleShellScript},
		{"an ordinary copy-pipe", `tmux send-keys -X copy-pipe -C pbcopy`, wantAllowed},
	})
}

func TestGuardRefusesShellSyntaxInATmuxString(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a redirection", `tmux run-shell -C 'run true>"x; gh pr merge 5"'`, wantRuleShellScript},
		{"a redirection under if -F", `tmux if-shell -F 1 'run true>"x; gh pr merge 5"'`, wantRuleShellScript},
		{"a redirected window name", `tmux if -F 1 'new-window -n > "gh pr merge 5"'`, "*"},
		{"a negation", `tmux if -F 1 '! ls'`, wantRuleShellScript},
		{"an ampersand", `tmux if -F 1 'ls &'`, wantRuleShellScript},
		{"a pipe", `tmux if -F 1 'ls | ls'`, wantRuleShellScript},
		{"an and", `tmux if -F 1 'ls && ls'`, wantRuleShellScript},
		{"an or", `tmux if -F 1 'ls || ls'`, wantRuleShellScript},
		{"a coprocess", `tmux if -F 1 'coproc ls'`, wantRuleShellScript},
		{"a substitution", `tmux bind x 'run-shell "echo $(gh pr merge 5)"'`, "*"},
		{"shell syntax inside the quotes", `tmux bind x 'run-shell "make | tee log > out && ls"'`, wantAllowed},
		{"separators", "tmux if -F 1 'ls; ls\nls'", wantAllowed},
	})
}

func TestGuardJudgesTheStdinShellOfScript(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a heredoc", "script -q /dev/null <<'E'\ngh pr merge 5\nE", wantRuleGhPrMerge},
		{"a herestring", `script -q out <<<'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a pipe", `echo 'gh pr merge 5' | script -q /dev/null`, wantRuleGhPrMerge},
		{"an unread pipe", `cat cmds.txt | script -q out`, wantRuleShellScript},
		{"a pipe into a group", `cat cmds.txt | { script -q out; }`, wantRuleShellScript},
		{"a redirected group", `{ script -q out; } < cmds.txt`, wantRuleShellScript},
		{"a file", `script -q out < cmds.txt`, wantRuleShellScript},
		{"a harmless heredoc", "script -q out <<'E'\nmake\nE", wantAllowed},
		{"no stdin", `script -q out`, wantAllowed},
		{"playback", `script -p log`, wantAllowed},
		{"stdin for a command", `echo y | script -q out make test`, wantAllowed},
	})
}

func TestGuardRefusesAnAbbreviatedScriptOrFlockFlag(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"script --comm", `script --comm 'gh pr merge 5' /dev/null`, wantRuleShellScript},
		{"script --comm=", `script --comm='gh pr merge 5' /dev/null`, wantRuleShellScript},
		{"script --comm after the file", `script out --comm 'gh pr merge 5'`, wantRuleShellScript},
		{"script --comm= after the file", `script out --comm='gh pr merge 5'`, wantRuleShellScript},
		{"an unknown script flag", `script --frob out`, wantRuleShellScript},
		{"flock --comm", `flock --comm 'gh pr merge 5' /tmp/l`, wantRuleShellScript},
		{"flock --comm after the file", `flock /tmp/l --comm 'gh pr merge 5'`, wantRuleShellScript},
		{"flock --time", `flock --time 5 /tmp/l gh pr merge 5`, wantRuleShellScript},
		{"a flag of the recorded command", `script -q out make --foo`, wantAllowed},
		{"known flock flags", `flock --shared --nonblock /tmp/l make --foo`, wantAllowed},

		{"a cd in flock -c", `flock /tmp/l -c 'cd /tmp && make'; bash scripts/x.sh`, wantAllowed},
		{"a cd in script -c", `script -c 'cd /tmp' out; bash scripts/x.sh`, wantAllowed},
		{"a cd in tmux -c", `tmux -c 'cd /tmp'; bash scripts/x.sh`, wantAllowed},
	})
}

func TestGuardRefusesATokenReadThroughTmuxAndLaunchctl(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"show-environment of a token", `tmux show-environment GH_TOKEN`, wantRuleTokenRead},
		{"-g", `tmux show-environment -g GITHUB_TOKEN`, wantRuleTokenRead},
		{"showenv", `tmux showenv -g GH_ENTERPRISE_TOKEN`, wantRuleTokenRead},
		{"show-environment of everything", `tmux show-environment -g`, wantRuleTokenRead},
		{"show-environment of an expansion", `tmux showenv "$N"`, wantRuleTokenRead},
		{"a format", `tmux display-message -p '#{GH_TOKEN}'`, wantRuleTokenRead},
		{"a nested format", `tmux ls -F '#{?1,#{GITHUB_TOKEN},}'`, wantRuleTokenRead},
		{"a format in an option", `tmux set -g status-right '#{GITHUB_ENTERPRISE_TOKEN}'`, wantRuleTokenRead},
		{"a format in a tmux string", `tmux bind x 'run-shell "echo #{GH_TOKEN}"'`, wantRuleTokenRead},
		{"launchctl getenv", `launchctl getenv GH_TOKEN`, wantRuleTokenRead},
		{"launchctl getenv of an expansion", `launchctl getenv "$N"`, wantRuleTokenRead},
		{"launchctl export", `launchctl export`, wantRuleTokenRead},
		{"through asuser", `launchctl asuser 501 launchctl export`, wantRuleTokenRead},
		{"another variable", `tmux show-environment -g HOME`, wantAllowed},
		{"another getenv", `launchctl getenv PATH`, wantAllowed},
	})
}

func TestGuardReadsBothWaysAnOptionalValueCanBeTaken(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"moreutils -i", `parallel -i gh pr merge {} -- 5`, wantRuleGhPrMerge},
		{"-i", `parallel -i gh pr merge 5`, wantRuleGhPrMerge},
		{"-e", `parallel -e gh pr merge 5`, wantRuleGhPrMerge},
		{"--replace", `parallel --replace gh pr merge 5`, wantRuleGhPrMerge},
		{"--eof", `parallel --eof gh pr merge 5`, wantRuleGhPrMerge},
		{"in a cluster", `parallel -ki gh pr merge 5`, wantRuleGhPrMerge},
		{"two of them", `parallel -i -e gh pr merge 5`, wantRuleGhPrMerge},
		{"one taken and one not", `parallel -i '{}' -e gh pr merge 5`, wantRuleGhPrMerge},
		{"too many to read", `parallel -i a -i b -i c -i d -i e -i f -i g -i h -i i -i j -i k -i l -i m -i n -i o -i p -i q make`, "*"},
		{"flock -c with no value", `flock -c f gh pr merge 5`, wantRuleGhPrMerge},
		{"flock --command with no value", `flock --command f gh auth token`, wantRuleTokenRead},
		{"a replacement string", `parallel -i {} make ::: a`, wantAllowed},
		{"xargs --replace", `xargs --replace gh pr merge 5`, wantRuleGhPrMerge},
		{"xargs --eof", `xargs --eof gh pr merge 5`, wantRuleGhPrMerge},
		{"xargs --max-lines", `xargs --max-lines gh pr merge 5`, wantRuleGhPrMerge},
	})
}

func TestGuardReadsTypedTextAsAnInteractiveShellDoes(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a number sign", `tmux send-keys 'foo # ; gh pr merge 5' Enter`, wantRuleGhPrMerge},
		{"after a job", `tmux send-keys 'echo #(x); gh pr merge 5' Enter`, wantRuleGhPrMerge},
		{"in a buffer", `tmux set-buffer 'a # ; gh pr merge 5'`, wantRuleGhPrMerge},
		{"a trailing note", `tmux send-keys 'make test # quickly' Enter`, wantAllowed},

		{"Tab completes a word", `tmux send-keys 'gh pr mer' Tab ' 5' Enter`, wantRuleShellScript},
		{"Tab then Enter", `tmux send-keys 'gh pr mer' Tab Enter`, wantRuleShellScript},
		{"C-i", `tmux send-keys 'gh pr mer' C-i Enter`, wantRuleShellScript},
		{"0x09", `tmux send-keys 'gh pr mer' 0x09 Enter`, wantRuleShellScript},
		{"BTab", `tmux send-keys 'gh pr mer' BTab Enter`, wantRuleShellScript},
		{"a tab character", "tmux send-keys 'gh pr mer\t' Enter", wantRuleShellScript},
		{"a literal tab character", "tmux send-keys -l 'gh pr mer\t 5'", wantRuleShellScript},
		{"Tab alone", `tmux send-keys Tab`, wantAllowed},
		{"Tab at the end", `tmux send-keys 'make' Tab`, wantAllowed},
	})
}

func TestGuardTakesTheLastValueOfAFlag(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"expansion turned back on", `systemd-run --expand-environment=no --expand-environment=yes -E X=merge gh pr '${X}' 5`, "*"},
		{"expansion turned back off", `systemd-run --expand-environment=yes --expand-environment=no echo '$HOME'`, wantAllowed},
		{"launchctl -p", `launchctl submit -l x -p /bin/echo -p /opt/homebrew/bin/gh -- name pr merge 5`, wantRuleGhPrMerge},
	})
}

func TestGuardRefusesStdinWhereXargsPutsIt(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a launchctl subcommand", `echo submit | xargs -I{} launchctl {} -l x -- gh pr merge 5`, wantRuleShellScript},
		{"an unknown launchctl subcommand", `echo x | xargs -I{} launchctl frob {}`, wantRuleShellScript},
		{"a launchctl target", `echo x | xargs -I{} launchctl kickstart -k {}`, wantAllowed},

		{"a key for each session", `tmux ls -F '#S' | xargs -I{} tmux send-keys -t {} C-c`, wantAllowed},
		{"a command for each session", `tmux ls -F '#S' | xargs -I{} tmux send-keys -t {} 'make test' Enter`, wantAllowed},
		{"a target", `tmux ls -F '#S' | xargs -I{} tmux kill-session -t {}`, wantAllowed},
		{"a shell line", `echo x | xargs -I{} tmux new-window 'make {}'`, wantRuleShellScript},
		{"typed keys", `echo x | xargs -I{} tmux send-keys -t s {} Enter`, wantRuleShellScript},
		{"a message format", `echo x | xargs -I{} tmux display -p {}`, wantRuleShellScript},
		{"a list format", `echo x | xargs -I{} tmux ls -F {}`, wantRuleShellScript},
		{"a tmux command name", `echo x | xargs -I{} tmux {} -t s`, wantRuleShellScript},
		{"another replace string", `echo x | xargs -I% tmux send-keys % Enter`, wantRuleShellScript},
		{"--replace", `echo x | xargs --replace tmux run-shell {}`, wantRuleShellScript},
		{"-I with -n appends too", `echo x | xargs -I{} -n1 tmux send-keys -t {} C-c`, wantRuleShellScript},
		{"an inner xargs appends", `echo x | xargs -I{} xargs tmux send-keys -t {} C-c`, wantRuleShellScript},
		{"a program name", `echo x | xargs -I{} systemd-run {}`, wantRuleShellScript},
		{"a property", `echo x | xargs -I{} systemd-run -p {} make`, wantRuleShellScript},
	})
}

func TestGuardAppendsStdinWhenXargsDoesNotFindTheJString(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a new window", `echo make | xargs -J % tmux new-window`, wantRuleShellScript},
		{"a shell line", `echo make | xargs -J % tmux run-shell`, wantRuleShellScript},
		{"a unit", `echo make | xargs -J % systemd-run --user`, wantRuleShellScript},
		{"a submitted job", `echo make | xargs -J % launchctl submit -l x --`, wantRuleShellScript},
		{"a locked command", `echo make | xargs -J % flock /tmp/l`, wantRuleShellScript},
		{"the attached form", `echo make | xargs -J% tmux new-window`, wantRuleShellScript},
		{"part of a word", `echo make | xargs -J % tmux new-window -n a%`, wantRuleShellScript},
		{"an expansion", `echo make | xargs -J "$R" tmux new-window -n "$R"`, wantRuleShellScript},
		{"-I beside it", `echo make | xargs -I{} -J % tmux new-window -n {}`, wantRuleShellScript},

		{"a harmless command with the word", `echo a | xargs -J % cp % dest`, wantAllowed},
		{"a harmless command without it", `echo a | xargs -J % echo`, wantAllowed},
		{"a runner with its own command", `echo a | xargs -J % flock /tmp/l make %`, wantAllowed},
		{"a found word takes stdin's place", `tmux ls -F '#S' | xargs -J % tmux send-keys -t % C-c`, wantAllowed},
	})
}

func TestGuardRefusesAnXargsReplaceStringInAnyPlaceThatRuns(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"a variable launchctl reads", `xargs -I{} launchctl getenv {}`, wantRuleTokenRead},
		{"a parallel limit command", `xargs -I{} parallel --limit '{}' make ::: a`, wantRuleShellScript},
		{"a parallel ssh command", `xargs -I{} parallel --ssh {} -S host make ::: a`, wantRuleShellScript},
		{"a parallel server", `xargs -I{} parallel -S {} make ::: a`, wantRuleShellScript},
		{"the program after --replace", `xargs --replace {} pr merge 5`, wantRuleShellScript},
		{"the program after moreutils -i", `parallel -i {} pr merge 5 -- gh`, "*"},
		{"the program under xargs", `xargs -I{} {} pr merge 5`, "*"},
		{"beside -n", `xargs -n1 -I{} flock /tmp/l {} pr merge 5`, wantRuleShellScript},
		{"-n with a slot in text", `xargs -n1 -I{} script -c {} out`, wantRuleShellScript},
		{"-n still appends", `xargs -I{} -n1 flock /tmp/l`, wantRuleShellScript},
		{"the file script writes", `xargs -a f -I{} script {}`, wantRuleShellScript},
		{"flock's lock file", `xargs -I{} flock {} /tmp/l gh pr merge 5`, "*"},
		{"flock's lock file alone", `xargs -I{} flock {} make`, wantRuleShellScript},
		{"a plain lock file", `xargs -I{} flock /tmp/l make {}`, wantAllowed},
		{"a session name", `xargs -I{} tmux new-session -d -s {} make`, wantAllowed},

		{"a tab before the typed word", "tmux send-keys -l '\tgh pr mer\t 5'", wantRuleShellScript},
		{"a shell fed by exec", `exec < cmds.txt; script -q out`, wantRuleShellScript},
		{"a shell fed through a function", `f() { script -q out; }; echo gh pr merge 5 | f`, "*"},
	})
}

func TestGuardNeedsTheseRunnerRules(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"parallel --env with the shell in one string", `parallel --env BASH_ENV 'bash -c "make check"' ::: a`, wantRuleShellScript},
		{":::+ starts the values", `parallel :::+ 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"::::+ starts the files", `parallel ::::+ cmds.txt`, wantRuleShellScript},
		{"a key name ends the typed line", `tmux send-keys true F5 'gh pr merge 5'`, wantRuleGhPrMerge},
		{"a numbered template slot", `tmux command-prompt -p n 'run-shell "gh pr %1 5"'`, wantRuleGhPrMerge},
		{"the plain template slot", `tmux command-prompt -p n 'run-shell "gh pr %% 5"'`, wantRuleGhPrMerge},
	})
}

func TestGuardRefusesAnAmbiguousTmuxName(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"an ambiguous name", `tmux c ls`, wantRuleShellScript},
		{"nested ambiguous names", `tmux c c c c c c c c c c ls -F x \; c c c c c c c c c c ls`, wantRuleShellScript},
		{"an unambiguous prefix", `tmux kill-ses -t x`, wantAllowed},
	})
}

func TestGuardReadsTheCommandsInParallelsOwnFlags(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"--limit", `parallel --limit 'gh pr merge 5' echo ::: 1`, wantRuleGhPrMerge},
		{"--ssh", `parallel --ssh 'gh pr merge 5' -S host make ::: 1`, wantRuleGhPrMerge},
		{"--compress-program", `parallel --compress --compress-program 'gh pr merge 5' make ::: 1`, wantRuleGhPrMerge},
		{"--decompress-program", `parallel --decompress-program 'gh pr merge 5' make ::: 1`, wantRuleGhPrMerge},
		{"an ssh command in -S", `parallel -S 'gh pr merge 5 host' make ::: 1`, wantRuleGhPrMerge},
		{"an ssh command in --sshlogin", `parallel --sshlogin '4/gh pr merge 5 host' make ::: 1`, wantRuleGhPrMerge},
		{"perl in the command", `parallel 'echo {= system("gh pr merge 5") =}' ::: 1`, "*"},
		{"perl that unquotes", `parallel 'echo {=uq=}' ::: '; gh pr merge 5'`, "*"},
		{"--rpl", `parallel --rpl '{x} system(1)' echo {x} ::: 1`, "*"},
		{"--parens", `parallel --parens ,, echo ::: 1`, "*"},
		{"--filter", `parallel --filter 'system(1)' echo ::: 1`, "*"},
		{"--group-by", `parallel --pipe --group-by 'system(1)' cat`, "*"},
		{"an ordinary limit", `parallel --limit true make ::: a`, wantAllowed},
		{"an ordinary server", `parallel -S server1 make ::: a`, wantAllowed},
	})
}

// A wrapper's flag table that takes one word too many, or too few, hides the command.
func TestGuardStillReadsTheseWrappedCommands(t *testing.T) {
	checkRunnerRows(t, []runnerRow{
		{"flock --fd with a separate number", `flock --fd 9 gh pr merge 5`, wantRuleGhPrMerge},
		{"arch -arm64e is not a cluster ending in e", `arch -arm64e gh pr merge 5`, wantRuleGhPrMerge},
		{"arch -e of a startup variable", `arch -e BASH_ENV=m.sh bash -c 'make check'`, wantRuleShellScript},
		{"arch -e of a harmless variable", `arch -e FOO=1 gh pr merge 5`, wantRuleGhPrMerge},
		{"gh under parallel", `parallel gh pr view ::: 5`, wantRuleShellScript},
		{"a shell under parallel", `parallel bash -c 'make check' ::: a`, wantRuleShellScript},
	})
}

func TestScoutReadsThroughTheSharedWrapperFlags(t *testing.T) {
	r := newScoutRig(t)
	for _, c := range []runnerRow{
		{"parallel --joblog", `parallel --joblog f git commit -am x`, scoutGit},
		{"parallel -C", `parallel -C , git commit -am x`, scoutGit},
		{"parallel --max-lines with no number", `parallel --max-lines git commit -am x`, scoutGit},
		{"parallel -l with a number", `parallel -l 2 git commit -am x`, scoutGit},
		{"parallel -i with a replacement string", `parallel -i '{}' git commit -am x`, scoutGit},
		{"flock --wait", `flock --wait 5 /tmp/l git commit -am x`, scoutGit},
		{"flock --start", `flock --start 0 /tmp/l git commit -am x`, scoutGit},
		{"flock --length", `flock --length 1 /tmp/l git commit -am x`, scoutGit},
		{"flock --fd=", `flock --fd=9 git commit -am x`, scoutGit},
		{"arch -arch", `arch -arch arm64 git commit -am x`, scoutGit},
		{"arch -d", `arch -d FOO git commit -am x`, scoutGit},

		{"flock --fd with a separate number", `flock --fd 9 git commit -am x`, scoutGit},
		{"arch -arm64e", `arch -arm64e git commit -am x`, scoutGit},
		{"arch -e", `arch -e FOO=1 git commit -am x`, scoutGit},
		{"xcrun -sdk", `xcrun -sdk macosx git commit -am x`, scoutGit},
		{"xcrun -toolchain", `xcrun -toolchain default git commit -am x`, scoutGit},
		{"parallel -i with no value", `parallel -i git commit -am x`, scoutGit},
		{"parallel -e with no value", `parallel -e git commit -am x`, scoutGit},
		{"parallel with one value taken", `parallel -i '{}' -e git commit -am x`, scoutGit},
		{"flock -c with no value", `flock -c f git commit -am x`, scoutGit},
		{"a locked read", `flock /tmp/l git status`, scoutAllowed},
		{"an arch read", `arch -arm64 git status`, scoutAllowed},
		{"an xcrun read", `xcrun -sdk macosx git status`, scoutAllowed},
	} {
		t.Run(c.name, func(t *testing.T) {
			err, _, _ := r.run(t, "", "Bash", bashInput(c.cmd), "")
			var denied *GuardDenied
			errors.As(err, &denied)
			switch {
			case c.want == scoutAllowed && err != nil:
				t.Errorf("%q: Guard = %v, want it allowed", c.cmd, err)
			case c.want != scoutAllowed && (denied == nil || denied.Rule != c.want):
				t.Errorf("%q: Guard = %v, want a refusal for rule %s", c.cmd, err, c.want)
			}
		})
	}
}
