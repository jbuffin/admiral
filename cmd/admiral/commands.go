package main

import (
	"flag"
	"fmt"
	"io"
	"runtime"

	"github.com/jbuffin/admiral/internal/cli"
)

type command struct {
	name    string
	summary string // its line in `admiral help`
	// internal commands are run by Admiral and the harnesses, not typed, so help leaves them out.
	internal bool
	run      func(args []string, std cli.IO) error
}

// commands is in the order `admiral help` lists them.
var commands = []command{
	{name: "setup", summary: "find your harnesses and set up fleets", run: cli.Setup},
	{name: "fleet", summary: "list, add, edit and check fleets", run: cli.Fleet},
	{name: "config", summary: "show, validate or edit the config", run: cli.Config},
	{name: "service", summary: "install, remove, start or stop Admiral as a service", run: cli.Service},
	{name: "doctor", summary: "warn about what this machine lacks for Admiral", run: cli.Doctor},
	{name: "ships", summary: "list, resume, relaunch and dismiss ships", run: cli.Ships},
	{name: "attach", summary: "attach this terminal to a ship", run: cli.Attach},
	{name: "crew", summary: "launch, message, list and close a ship's crew boats", run: cli.Crew},
	{name: "inbox", summary: "list what is waiting on you", run: cli.Inbox},
	{name: "orders", summary: "list orders, or add one", run: cli.Orders},
	{name: "campaigns", summary: "follow an issue as a campaign, or link issues into one", run: cli.Campaigns},
	{name: "github", summary: "read pull requests' state and checks, or the API budget", run: cli.GitHub},
	{name: "outcomes", summary: "print the outcome log", run: cli.Outcomes},
	{name: "hold", summary: "turn Hold fire on or off, or show it", run: cli.Hold},
	{name: "risks", summary: "show the accepted Codex and Copilot risks", run: cli.Risks},
	{name: "lock", summary: "hold a locked resource while a command runs", run: cli.Lock},
	{name: "chat", summary: "ask a question in the chat, or restart AdmiralBot", run: cli.Chat},
	{name: "message", summary: "send AdmiralBot a message from inside a ship", run: cli.Message},
	{name: "advise", summary: "ask whether a decision is low or high stakes", run: cli.Advise},
	{name: "pair", summary: "make a pairing code for a new device", run: cli.Pair},
	{name: "devices", summary: "list, rename and revoke paired devices", run: cli.Devices},
	{name: "stations", summary: "list, add and remove paired stations", run: cli.Stations},
	{name: "completion", summary: "print the zsh or bash completion script", run: cli.Completion},

	{name: "hook", internal: true, run: cli.Hook},
	{name: "guard", internal: true, run: cli.Guard},
	{name: "ship-note", internal: true, run: cli.ShipNote},
	{name: "statusline", internal: true, run: cli.Statusline},
	{name: "mcp", internal: true, run: cli.MCP},
	{name: "mcp-probe", internal: true, run: cli.MCPProbe},
	{name: "host", internal: true, run: func(args []string, std cli.IO) error { return cli.Host(args, version, std) }},
	{name: "codex-pane", internal: true, run: cli.CodexPane},
	{name: "copilot-pane", internal: true, run: cli.CopilotPane},
}

func serverFlags() (fs *flag.FlagSet, listen *string) {
	fs = flag.NewFlagSet("admiral", flag.ContinueOnError)
	return fs, fs.String("listen", "", listenHelp(runtime.GOOS))
}

func printHelp(w io.Writer) {
	fmt.Fprint(w, "usage: admiral [flags]            start the server\n       admiral <command> [args]   run a command\n\nCommands:\n")
	for _, c := range commands {
		if !c.internal {
			fmt.Fprintf(w, "  %-12s%s\n", c.name, c.summary)
		}
	}
	fmt.Fprint(w, "\nRun `admiral <command> --help` for a command's own usage.\n\nFlags:\n")
	fs, _ := serverFlags()
	fs.VisitAll(func(f *flag.Flag) {
		value, usage := flag.UnquoteUsage(f)
		fmt.Fprintf(w, "  --%s %s\n      %s\n", f.Name, value, usage)
	})
	fmt.Fprint(w, "  --version\n      print the version and exit\n  -h, --help\n      print this help and exit\n")
}
