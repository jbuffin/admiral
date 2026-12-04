package auth

import (
	"errors"
	"net/http"
)

// ErrMirrorConflict is what the mirror writer returns when the config file can't take the write.
var ErrMirrorConflict = errors.New("the config file can't be written")

// WithHomeMirror gives the config file's copy of the home station: read returns it, write replaces it, "" for unset.
func WithHomeMirror(read func() string, write func(stationID string) error) Option {
	return func(*Auth) {}
}

// WithConfigView gives the body a changed home station answers with.
func WithConfigView(view func() any) Option {
	return func(*Auth) {}
}

func (a *Auth) serveHomeStation(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "not implemented"})
}
