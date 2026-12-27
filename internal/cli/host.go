package cli

import (
	"context"
	"strconv"

	"github.com/jbuffin/admiral/internal/hostpipe"
)

// Host is the process that holds a Windows home's sessions; the server starts it, so it is not for typing.
func Host(args []string, version string, _ IO) error {
	var ready uint64
	if len(args) > 0 {
		var err error
		if len(args) != 2 || args[0] != "--ready" {
			return usagef("%s", Usage("host"))
		}
		if ready, err = strconv.ParseUint(args[1], 10, strconv.IntSize); err != nil {
			return usagef("%s", Usage("host"))
		}
	}
	return hostpipe.Run(context.Background(), version, uintptr(ready))
}
