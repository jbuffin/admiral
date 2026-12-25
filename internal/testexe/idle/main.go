// Command idle is the program of a test's pane that must still be there when the test looks.
package main

import (
	"io"
	"os"
)

func main() { _, _ = io.Copy(io.Discard, os.Stdin) }
