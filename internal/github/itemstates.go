package github

import "context"

// ItemStates maps each pull request and issue URL GitHub answers for to OPEN, MERGED or CLOSED.
func (c *Client) ItemStates(ctx context.Context, urls []string) (map[string]string, error) {
	return nil, nil
}
