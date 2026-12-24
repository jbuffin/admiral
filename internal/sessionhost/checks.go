package sessionhost

import (
	"fmt"
	"slices"
	"strconv"
)

// These are what a SessionHost that runs no tmux shares with the tmux host, so the two cannot drift apart.

// SubscriberBuffer is how many events a subscriber may leave unread before it is Lagged.
const SubscriberBuffer = 256

// SignalName is the name a row gives the signal of that number.
func SignalName(n int) string { return signalName(strconv.Itoa(n)) }

// OptionNames are the options a Subscribe event can name, in the order their changes are published.
func OptionNames() []string { return slices.Clone(optionNames) }

// CheckOptionName refuses a name no option can have.
func CheckOptionName(name string) error {
	if !optionName.MatchString(name) {
		return fmt.Errorf("sessionhost: %q is not an option name", name)
	}
	return nil
}

// CheckOptions refuses what SetOptions cannot write in one call; a pane target takes tmux's own id, such as %3.
func CheckOptions(t Target, opts []Option) error {
	cmds, err := optionWrites(t, opts)
	if err != nil {
		return err
	}
	return checkUnit(cmds, len(opts), maxCommand)
}

// CheckPaneBatches refuses what SetPaneBatches cannot write in one call; each Pane is tmux's own id.
func CheckPaneBatches(batches []PaneBatch) error {
	cmds, count, err := paneBatchWrites(batches)
	if err != nil || len(cmds) == 0 {
		return err
	}
	return checkUnit(cmds, count, MaxMessage)
}
