package inbox

import "time"

// OfflineLine is the facts of a station's offline line; Back is zero while the station is still offline.
type OfflineLine struct {
	Station string    `json:"station"`
	Since   time.Time `json:"since"`
	Drops   int       `json:"drops"`
	Back    time.Time `json:"back,omitzero"`
}

// OfflineLine is the offline line's facts, false for any other item.
func (it Item) OfflineLine() (OfflineLine, bool) { return OfflineLine{}, false }

// StationWentOffline is a compile-only stub.
func (s *Service) StationWentOffline(station, name string, at time.Time) error { return nil }

// StationCameBack is a compile-only stub.
func (s *Service) StationCameBack(station string, at time.Time) error { return nil }
