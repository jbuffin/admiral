package cli

import "github.com/jbuffin/admiral/internal/hostpipe"

// dialPipe checks the pipe's owner before it sends a byte.
var dialPipe = hostpipe.DialPipe
