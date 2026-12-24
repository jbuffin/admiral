package github

import (
	"errors"
	"strings"
)

type rateLimitError struct{ err error }

func (e *rateLimitError) Error() string { return e.err.Error() }
func (e *rateLimitError) Unwrap() error { return e.err }

// rateLimitType reports GitHub's error type for a spent GraphQL budget, under both spellings it has used.
func rateLimitType(t string) bool { return t == "RATE_LIMIT" || t == "RATE_LIMITED" }

// rateLimitMessage reads a refusal that carries no error type.
func rateLimitMessage(msg string) bool { return strings.Contains(msg, "API rate limit") }

// GraphQLRateLimited reports whether err is GitHub refusing a GraphQL request for its rate limit.
func GraphQLRateLimited(err error) bool {
	var rl *rateLimitError
	// gh's stderr is all that survives some refusals, so the message counts too.
	return errors.As(err, &rl) || err != nil && rateLimitMessage(err.Error())
}
