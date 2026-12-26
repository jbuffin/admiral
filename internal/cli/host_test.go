package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestHostTakesOnlyItsReadyHandle(t *testing.T) {
	for _, args := range [][]string{{"extra"}, {"--ready"}, {"--ready", "nine"}, {"--port", "1"}} {
		var usage *UsageError
		if err := Host(args, "v", IO{}); !errors.As(err, &usage) || !strings.Contains(usage.Error(), "admiral host") {
			t.Errorf("Host(%q) = %v, want its usage", args, err)
		}
	}
}
