package ships

import "github.com/jbuffin/admiral/internal/launcher"

// resumedRun is the Commodore run a launch resumes, if its first line says it resumes one.
func resumedRun(launcher.Request) (string, bool) { return "", false }
