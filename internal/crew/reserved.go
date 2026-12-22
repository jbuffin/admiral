package crew

import "regexp"

// Windows reserves a device name with any extension, so the part before the first dot decides.
var reservedName = regexp.MustCompile(`(?i)^(con|nul|aux|prn|com[1-9]|lpt[1-9])(\..*)?$`)

// ReservedName reports whether name is a Windows device name, which no new ship or crew member may take.
func ReservedName(name string) bool { return reservedName.MatchString(name) }
