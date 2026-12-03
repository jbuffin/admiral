// Package station holds this Mac's station identity.
package station

// Identity is a station's fixed ID and short name.
type Identity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Lookup reads the Mac's names.
type Lookup struct {
	ComputerName func() (string, error)
	Hostname     func() (string, error)
}

// DefaultName is the short name a station starts with.
func DefaultName(computerName, hostname string) string { return "" }

// Load returns the identity kept under home, making it on first use.
func Load(home string, lookup Lookup) (Identity, error) { return Identity{}, nil }
