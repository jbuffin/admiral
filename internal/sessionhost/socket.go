package sessionhost

// FleetSocket is where a fleet's tmux server listens; it creates nothing. Stub: the implementer fills it in.
func FleetSocket(home, fleet string, fleets []string) (string, error) { return "", nil }

// EnsureTmuxDir creates and checks <home>/tmux, returning its path. Stub: the implementer fills it in.
func EnsureTmuxDir(home string) (string, error) { return "", nil }
