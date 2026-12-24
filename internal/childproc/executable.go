package childproc

import "github.com/jbuffin/admiral/internal/childenv"

// The rules are childenv's, which cannot import this package.
var (
	IsProgramName = childenv.IsProgramName
	IsBatch       = childenv.IsBatch
	WindowsNames  = childenv.WindowsNames
)
