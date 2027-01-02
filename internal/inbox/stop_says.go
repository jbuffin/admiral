package inbox

// A station reads these refusals of another's answer routes, so the routes and the reader share the words.

// ShipNoLongerWaitsSays is next's refusal of a stop the ship has passed.
func ShipNoLongerWaitsSays(session string) string {
	return "ship " + session + " no longer waits on that stop"
}

// StopAnsweredSays is answer's refusal of a stop the ship or crew boat has passed.
func StopAnsweredSays(what string) string {
	return "that stop of " + what + " is already answered or has moved on"
}

// ItemAnsweredSays is the item routes' refusal of an item that has its answer.
func ItemAnsweredSays(id string) string {
	return "item " + id + " is already answered"
}
