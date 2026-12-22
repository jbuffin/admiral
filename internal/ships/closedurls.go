package ships

import "context"

// ItemGitHub reads whether pull requests and issues are open, merged or closed.
type ItemGitHub interface {
	ItemStates(ctx context.Context, urls []string) (map[string]string, error)
}
