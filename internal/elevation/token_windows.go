package elevation

import "golang.org/x/sys/windows"

func tokenElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }
