package auth

// PairedStation is another station this Admiral is paired with, and how to call it.
type PairedStation struct {
	ID, Name, URL, Token string
}

// PairedStations lists the stations this Admiral is paired with.
func (a *Auth) PairedStations() []PairedStation { return nil }

// OnStationsChanged calls changed after a station is added, replaced or removed.
func (a *Auth) OnStationsChanged(changed func()) {}
