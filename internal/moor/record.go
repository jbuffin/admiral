package moor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/savefile"
)

// Skill is what the ship ran: a feedback round relaunches the same one.
type Skill struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Record is a moored ship, kept in $ADMIRAL_HOME/moored/<name>.json while no tmux session holds it.
type Record struct {
	Name     string `json:"name"`
	Session  string `json:"session"`
	Fleet    string `json:"fleet"`
	Harness  string `json:"harness"`
	Model    string `json:"model"`
	Skill    Skill  `json:"skill"`
	Checkout string `json:"checkout"`
	// The order the ship was launched from, so the order's row shows its ship while it is moored.
	Source  string `json:"source"`
	Panel   string `json:"panel"`
	OrderID string `json:"order_id"`
	// OrderStation is the station holding the order's source, when that is not this one.
	OrderStation string `json:"order_station,omitempty"`
	// LaunchingStation and LaunchingFleet are the station and fleet that launched this ship across a fleet link.
	LaunchingStation string `json:"launching_station,omitempty"`
	LaunchingFleet   string `json:"launching_fleet,omitempty"`
	// SentByStation is the paired station whose request launched this ship, whichever fleet owns it.
	SentByStation string   `json:"sent_by_station,omitempty"`
	URL           string   `json:"url"`
	Issues        []string `json:"issues,omitempty"`
	Title         string   `json:"title"`
	Link          string   `json:"link,omitempty"`
	PRs           []string `json:"prs"`
	// Reviewing is the subset of PRs the ship reviews and did not open.
	Reviewing []string `json:"reviewing,omitempty"`
	Resume    string   `json:"resume"`
	Round     int      `json:"round"`
	// Via is who launched the ship when it was not the engineer.
	Via string `json:"via,omitempty"`
	// Chat is the ship's chat:<message id> launch key, so a moored ship still holds its message.
	Chat string `json:"chat,omitempty"`
	// Routine is the ship's routine:<id> launch key, so a moored ship still holds its routine.
	Routine string `json:"routine,omitempty"`
	// Commitment is the ship's commitment:<id> launch key, so a moored ship still holds its commitment.
	Commitment string `json:"commitment,omitempty"`
	// AutoMerge has the server merge the ship's pull requests once GitHub allows it and no check is failing or running.
	AutoMerge bool `json:"auto_merge,omitempty"`
	// Launched is the ship's launch stamp, so a ship trigger recorded on a moored ship pairs with its outcome records.
	Launched string `json:"launched,omitempty"`
	// FirstLaunched is the stamp of the ship's first launch, which a wake never moves.
	FirstLaunched string `json:"first_launched,omitempty"`
	// Resources the ship held, so a round holds the same.
	Resources []string  `json:"resources"`
	MooredAt  time.Time `json:"moored_at"`
}

func dir(home string) string { return filepath.Join(home, "moored") }

func checkName(name string) error {
	if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return errors.New("moor: " + name + " is not a name a record can have")
	}
	return nil
}

// Write replaces the ship's record. The name is a ship name, never a path.
func Write(home string, r Record) error { return writeJSON(dir(home), r.Name, r) }

func writeJSON(dir, name string, v any) error {
	if err := checkName(name); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return savefile.Write(filepath.Join(dir, name+".json"), append(b, '\n'), savefile.Options{})
}

// List reads every record, skipping one that is not valid JSON.
func List(home string) ([]Record, error) {
	out, err := readAll(dir(home), func(r Record) string { return r.Name })
	for i := range out {
		out[i].Round = max(out[i].Round, 0) // a negative one would read as a first launch
	}
	return out, err
}

func readAll[T any](dir string, name func(T) string) ([]T, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []T
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := savefile.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var r T
		if json.Unmarshal(b, &r) == nil && name(r) != "" {
			out = append(out, r)
		}
	}
	return out, nil
}
