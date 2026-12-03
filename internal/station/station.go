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

// Load returns the identity kept under home, making it on first use.
func Load(home string, lookup Lookup) (Identity, error) {
	path := filepath.Join(home, fileName)
	var id Identity
	body, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		random := make([]byte, 16)
		if _, err := rand.Read(random); err != nil {
			return Identity{}, err
		}
		id.ID = hex.EncodeToString(random)
	case err != nil:
		return Identity{}, err
	default:
		// A new ID would orphan paired stations, so a damaged file is never replaced.
		if err := json.Unmarshal(body, &id); err != nil {
			return Identity{}, fmt.Errorf("%s: %w", path, err)
		}
		if id.ID == "" {
			return Identity{}, fmt.Errorf("%s: no id", path)
		}
		if id.Name != "" {
			return id, nil
		}
	}
	id.Name = DefaultName(ask(lookup.ComputerName), ask(lookup.Hostname))
	if err := save(path, id); err != nil {
		return Identity{}, err
	}
	return id, nil
}

func ask(look func() (string, error)) string {
	name, err := look()
	if err != nil {
		return ""
	}
	return name
}

func save(path string, id Identity) error {
	body, err := json.Marshal(id)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+fileName+".*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(append(body, '\n'))
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
