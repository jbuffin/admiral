package sessionhost

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The options a conditional write passes its values through, so no value is ever read as part of a format or a command.
const (
	ifHeld  = Prefix + "if-held-"
	ifNext  = Prefix + "if-next-"
	ifWrote = Prefix + "if-wrote"
)

func (o serverOps) SetPaneOptionsIf(ctx context.Context, pane PaneID, held map[string]string, opts []Option) (bool, error) {
	if err := o.ready(ctx); err != nil {
		return false, err
	}
	if _, err := checkOptions(opts); err != nil {
		return false, err
	}
	target := string(pane)
	var cmd []string
	add := func(args ...string) { cmd = append(append(cmd, args...), ";") }
	var temps []string
	cond := "1"
	// The first write is not quiet, so a gone pane stops the list.
	add("set-option", "-p", "-t", target, ifWrote, "0")
	for i, name := range slices.Sorted(maps.Keys(held)) {
		if !optionName.MatchString(name) {
			return false, fmt.Errorf("sessionhost: %q is not an option name", name)
		}
		temp := fmt.Sprint(ifHeld, i)
		temps = append(temps, temp)
		add("set-option", "-p", "-t", target, temp, held[name])
		cond = fmt.Sprintf("#{&&:%s,#{==:#{%s%s},#{%s}}}", cond, Prefix, name, temp)
	}
	var then []string
	for i, opt := range opts {
		if !opt.Unset {
			temp := fmt.Sprint(ifNext, i)
			temps = append(temps, temp)
			add("set-option", "-p", "-t", target, temp, opt.Value)
			opt.Value = "#{" + temp + "}"
		}
		args := setOptionArgs("set-option", true, target, opt)
		if !opt.Unset {
			args = slices.Insert(args, 1, "-F")
		}
		then = append(then, quoteArgs(args))
	}
	then = append(then, quoteArgs([]string{"set-option", "-p", "-t", target, ifWrote, "1"}))
	add("if-shell", "-F", "-t", target, cond, strings.Join(then, " ; "))
	add("display-message", "-p", "-t", target, "#{"+ifWrote+"}")
	for _, temp := range append(temps, ifWrote) {
		add("set-option", "-p", "-u", "-q", "-t", target, temp)
	}
	cmd = cmd[:len(cmd)-1]
	if CommandSize(cmd) > maxCommand || len(cmd) > maxArgs {
		return false, &LimitError{fmt.Sprintf("%d options are too many to write in one tmux call", len(opts))}
	}
	out, err := o.srv.run(call{ctx: ctx, args: cmd})
	if err != nil {
		return false, classify(err, true)
	}
	return strings.TrimSpace(out) == "1", nil
}

// quoteArgs is args as one command of a tmux command string, each taken literally.
func quoteArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}
