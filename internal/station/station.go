// Package station holds this Mac's station identity.
package station

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

const fileName = "station.json"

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

// SystemLookup reads the names of the Mac Admiral runs on.
func SystemLookup() Lookup {
	return Lookup{
		ComputerName: func() (string, error) {
			out, err := exec.Command("scutil", "--get", "ComputerName").Output()
			return string(out), err
		},
		Hostname: os.Hostname,
	}
}

var idShape = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidID reports whether id has the shape of a station ID.
func ValidID(id string) bool { return idShape.MatchString(id) }

var possessive = regexp.MustCompile(`['’]s(\s|$)`)

// DefaultName is the short name a station starts with.
func DefaultName(computerName, hostname string) string {
	name := strings.TrimSpace(computerName)
	if at := possessive.FindStringIndex(name); at != nil {
		name = strings.TrimSpace(name[at[1]:])
	}
	if name == "" {
		name = strings.TrimSuffix(strings.TrimSpace(hostname), ".local")
	}
	if name == "" {
		name = "Admiral"
	}
	return name
}

// stored is station.json; name is there only once one was set, so a default is never kept.
type stored struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Load returns the identity kept under home, making its ID on first use.
func Load(home string, lookup Lookup) (Identity, error) {
	path := filepath.Join(home, fileName)
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = create(path)
		// Another process may have made the file first; its ID is the one that stays.
		if err == nil || errors.Is(err, fs.ErrExist) {
			body, err = os.ReadFile(path)
		}
	}
	if err != nil {
		return Identity{}, err
	}
	// A new ID would orphan paired stations, so a damaged file is never replaced.
	var file stored
	if err := json.Unmarshal(body, &file); err != nil {
		return Identity{}, fmt.Errorf("%s: %w", path, err)
	}
	if !idShape.MatchString(file.ID) {
		return Identity{}, fmt.Errorf("%s: id is not 32 lowercase hex characters", path)
	}
	if file.Name == "" {
		file.Name = DefaultName(ask(lookup.ComputerName), ask(lookup.Hostname))
	}
	return Identity(file), nil
}

func ask(look func() (string, error)) string {
	name, err := look()
	if err != nil {
		return ""
	}
	return name
}

// create writes a file with a new ID, and fails with fs.ErrExist rather than replace one.
func create(path string) error {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	body, err := json.Marshal(stored{ID: hex.EncodeToString(random)})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+fileName+".*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(append(body, '\n'))
	if werr == nil {
		werr = tmp.Sync()
	}
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return err
	}
	// Unlike a rename, a link never replaces the target.
	return os.Link(tmp.Name(), path)
}
