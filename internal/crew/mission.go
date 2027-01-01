package crew

// Mission is one mission resolved from a layer directory.
type Mission struct {
	Layer, File, Name, PickMeWhen, SourceOfTruth string
	TaskForce                                    []string
	Builder, Checker, StopRule, Delivery         string
	Procedure                                    string
}

// MissionInput is everything ListMissions reads.
type MissionInput struct {
	Admiral bool
	Layers  map[string]string // label to directory
}

// MissionResult is what the layers resolve to.
type MissionResult struct {
	Missions         []Mission
	Errors, Warnings []Diagnostic
}

// CheckMission reads one mission file's bytes. problem is the first rule it breaks, nil when valid.
func CheckMission(raw []byte, stem string) (m Mission, warnings []Diagnostic, problem *Diagnostic) {
	return Mission{}, nil, nil
}

// ListMissions resolves the layered mission directories.
func ListMissions(in MissionInput) MissionResult { return MissionResult{} }
