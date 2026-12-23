package conptyhost

// NewConPTY is a host whose panes run their programs on pseudoconsoles.
func NewConPTY(version string) *Host { return New(version) }
