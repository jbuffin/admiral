package station

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/jbuffin/admiral/internal/savefile"
)

// SetName saves name as this station's name, keeping its ID.
func SetName(home, name string) error {
	path := filepath.Join(home, fileName)
	// A missing or damaged file is never written over: it would take a new ID with it.
	body, err := savefile.ReadFile(path)
	if err != nil {
		return err
	}
	var file stored
	if err := json.Unmarshal(body, &file); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if !idShape.MatchString(file.ID) {
		return fmt.Errorf("%s: id is not 32 lowercase hex characters", path)
	}
	file.Name = name
	if body, err = json.Marshal(file); err != nil {
		return err
	}
	return savefile.Write(path, append(body, '\n'), savefile.Options{Sync: true})
}
