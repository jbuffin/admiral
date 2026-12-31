// Package station holds this computer's station identity.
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
	"runtime"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/savefile"
)

const fileName = "station.json"

// Identity is a station's fixed ID and short name.
type Identity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Lookup reads the computer's names.
type Lookup struct {
	// GOOS is the platform the names come from: only Windows generates names worth replacing.
	GOOS         string
	ComputerName func() (string, error)
	Hostname     func() (string, error)
}

// SystemLookup reads the names of the machine Admiral runs on.
func SystemLookup() Lookup {
	run := func(name string, args ...string) ([]byte, error) {
		cmd := exec.Command(name, args...)
		cmd.Env = childenv.Base()
		return cmd.Output()
	}
	return lookupFor(runtime.GOOS, run, os.ReadFile)
}

// lookupFor is SystemLookup for goos, with the commands and files it reads passed in.
func lookupFor(goos string, run func(string, ...string) ([]byte, error), readFile func(string) ([]byte, error)) Lookup {
	l := Lookup{GOOS: goos, Hostname: os.Hostname}
	if goos == "windows" {
		// On Windows this is GetComputerNameEx, so there is no command to run.
		l.ComputerName = os.Hostname
		return l
	}
	if goos == "linux" {
		l.ComputerName = func() (string, error) { return prettyHostname(run, readFile) }
		return l
	}
	l.ComputerName = func() (string, error) {
		out, err := run("scutil", "--get", "ComputerName")
		return string(out), err
	}
	return l
}

// prettyHostname is what systemd calls the machine's display name: hostnamectl says it, else /etc/machine-info holds it.
func prettyHostname(run func(string, ...string) ([]byte, error), readFile func(string) ([]byte, error)) (string, error) {
	if out, err := run("hostnamectl", "--pretty"); err == nil {
		if name := strings.TrimSpace(string(out)); name != "" {
			return name, nil
		}
	}
	b, err := readFile("/etc/machine-info")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_HOSTNAME="); ok {
			if name := unquoteMachineInfo(v); name != "" {
				return name, nil
			}
		}
	}
	return "", errors.New("no pretty hostname")
}

// unquoteMachineInfo reads a value the way os-release(5) writes it: bare, or in single or double quotes with backslash escapes.
func unquoteMachineInfo(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		v = v[1 : len(v)-1]
	}
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
		}
		b.WriteByte(v[i])
	}
	return strings.TrimSpace(b.String())
}

var idShape = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidID reports whether id has the shape of a station ID.
func ValidID(id string) bool { return idShape.MatchString(id) }

var possessive = regexp.MustCompile(`['’]s(\s|$)`)

// Only Windows' own names: one a person chose, such as LAPTOP-KITCHEN, has no digit.
var generatedPCName = regexp.MustCompile(`^(DESKTOP|LAPTOP)-[A-Z0-9]*[0-9][A-Z0-9]*$`)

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
	body, err := savefile.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = create(path)
		// Another process may have made the file first; its ID is the one that stays.
		if err == nil || errors.Is(err, fs.ErrExist) {
			body, err = savefile.ReadFile(path)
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
		file.Name = ComputerDefault(lookup)
	}
	return Identity(file), nil
}

// ComputerDefault is the name a station takes from the computer it runs on.
func ComputerDefault(lookup Lookup) string {
	name := DefaultName(ask(lookup.ComputerName), ask(lookup.Hostname))
	if lookup.GOOS == "windows" && generatedPCName.MatchString(name) {
		return "PC"
	}
	return name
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
