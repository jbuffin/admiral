package cli

import "github.com/jbuffin/admiral/internal/sessionhost"

// argv spells writes as the tmux call each one stands for, so a test can name the exact option and value.
func argv(pane string, writes []sessionhost.Option) []string {
	var out []string
	for _, w := range writes {
		if len(out) > 0 {
			out = append(out, ";")
		}
		if w.Unset {
			out = append(out, unsetPaneArgv(pane, sessionhost.Prefix+w.Name)...)
		} else {
			out = append(out, "set", "-p", "-t", pane, sessionhost.Prefix+w.Name, w.Value)
		}
	}
	return out
}

func unsetPaneArgv(pane, option string) []string {
	return []string{"set", "-p", "-u", "-q", "-t", pane, option}
}

// argvWrite is a status line write seam that hands write the same spelling.
func argvWrite(write func(call []string) error) func([]sessionhost.PaneBatch) error {
	return func(batches []sessionhost.PaneBatch) error {
		for _, b := range batches {
			if err := write(argv(string(b.Pane), b.Options)); err != nil {
				return err
			}
		}
		return nil
	}
}
