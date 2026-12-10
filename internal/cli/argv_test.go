package cli

import "github.com/jbuffin/admiral/internal/sessionhost"

// argv spells writes as the tmux call each one stands for, so a test can name the exact option and value.
func argv(pane string, writes []sessionhost.Option) []string {
	var calls [][]string
	for _, w := range writes {
		if w.Unset {
			calls = append(calls, sessionhost.UnsetPaneCall(pane, sessionhost.Prefix+w.Name))
		} else {
			calls = append(calls, sessionhost.SetPaneCall(pane, sessionhost.Prefix+w.Name, w.Value))
		}
	}
	if calls == nil {
		return nil
	}
	return sessionhost.Join(calls...)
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
