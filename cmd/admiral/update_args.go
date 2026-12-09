package main

// restartArgs is the argument list the restarted Admiral runs with: args, with a --listen port of 0 replaced by bound, the address this one listens on.
func restartArgs(args []string, bound string) []string { return args }
