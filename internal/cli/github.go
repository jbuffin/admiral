package cli

import (
	"errors"

	"github.com/jbuffin/admiral/internal/cadence"
)

// GitHub reads pull requests and the GraphQL limit through the gh of whoever runs it.
func GitHub(args []string, std IO) error { return githubCommand(args, std, cadence.Real{}) }

func githubCommand([]string, IO, cadence.Clock) error {
	return errors.New("admiral github: not implemented")
}
