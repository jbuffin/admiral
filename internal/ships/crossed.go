package ships

// OwnerFleet is the fleet whose automation (ship cards, need cards, the brief, commitments, routines, report turns)
// owns sh as seen from the station with this ID. A ship another station's fleet launched across a link belongs to that
// fleet, on that station only; on the station it runs on its own fleet stands back, so the answer is "". Any other ship
// belongs to its own fleet.
func (sh Ship) OwnerFleet(station string) string {
	switch sh.LaunchingStation {
	case "":
		return sh.Fleet
	case station:
		return sh.LaunchingFleet
	}
	return ""
}
