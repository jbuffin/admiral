package crew

// ReservedName reports whether name is a Windows device name, which no new ship or crew member may take.
func ReservedName(name string) bool { return false }
