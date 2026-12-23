package main

import (
	"strings"

	"github.com/jbuffin/admiral/internal/elevation"
)

// isElevated is replaced only by the gate's tests; nothing a user can set turns the check off.
var isElevated = elevation.Current

// Exit 2 blocks a tool call before it runs, but from Stop it would keep Claude Code going.
func refusalCode(args []string) int {
	if len(args) > 0 && args[0] == "guard" || len(args) > 1 && args[0] == "hook" && strings.EqualFold(args[1], "PreToolUse") {
		return 2
	}
	return 1
}
