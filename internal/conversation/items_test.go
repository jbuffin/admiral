// ItemURLsInText finds the pull request and issue URLs a launch's text names.
package conversation_test

import (
	"reflect"
	"testing"

	"github.com/jbuffin/admiral/internal/conversation"
)

func TestItemURLsInTextFindsPullRequestAndIssueURLsInOrderWithoutTheirTailsOrWrapping(t *testing.T) {
	const (
		pr    = "https://github.com/acme/widgets/pull/7"
		issue = "https://github.com/acme/widgets/issues/3"
		ghes  = "https://ghe.example.com/globex/app/pull/12"
		files = "https://github.com/acme/widgets/pull/8"
		note  = "https://github.com/acme/widgets/issues/4"
		query = "https://github.com/acme/widgets/pull/9"
	)
	text := "Build on <" + issue + ">, then (" + pr + "). See [that](" + ghes + "), " + files + "/files and " +
		note + "#issuecomment-5 or " + query + "?tab=checks: again " + pr + ".\n" +
		"Not these: https://github.com/acme/widgets/issues https://github.com/acme/widgets/pull/ " +
		"https://github.com/acme/widgets/commit/abc123 https://github.com/acme/widgets"

	got := conversation.ItemURLsInText(text)
	if want := []string{issue, pr, ghes, files, note, query}; !reflect.DeepEqual(got, want) {
		t.Errorf("ItemURLsInText = %q, want %q", got, want)
	}
}
