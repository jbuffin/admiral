package station

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SetName saves name as this station's name, keeping its ID.
func SetName(home, name string) error {
	path := filepath.Join(home, fileName)
	// A missing or damaged file is never written over: it would take a new ID with it.
	body, err := os.ReadFile(path)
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
	tmp, err := os.CreateTemp(home, "."+fileName+".*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	_, werr := tmp.Write(append(body, '\n'))
	if werr == nil {
		werr = tmp.Sync()
	}
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
