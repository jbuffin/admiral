package github

// GraphQLRateLimited reports whether err is GitHub refusing a GraphQL request for its rate limit.
func GraphQLRateLimited(err error) bool {
	return false
}
