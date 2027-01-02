package auth

import "slices"

// PairedStation is another station this Admiral is paired with, and how to call it.
type PairedStation struct {
	ID, Name, URL, Token string
}

// PairedStations lists the stations this Admiral is paired with.
func (a *Auth) PairedStations() []PairedStation {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]PairedStation, 0, len(a.stations))
	for _, s := range a.stations {
		out = append(out, PairedStation{ID: s.ID, Name: s.Name, URL: a.peerURL(s.NodeName), Token: s.PeerToken})
	}
	return out
}

// OnStationsChanged calls changed after a station's record is added, changed or removed, and after any station is renamed.
func (a *Auth) OnStationsChanged(changed func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.onStations = append(a.onStations, changed)
}

// Callers don't hold mu: a listener reads the stations.
func (a *Auth) stationsChanged() {
	a.mu.Lock()
	listeners := slices.Clone(a.onStations)
	a.mu.Unlock()
	for _, changed := range listeners {
		changed()
	}
}
