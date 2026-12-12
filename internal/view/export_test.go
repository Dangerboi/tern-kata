package view

const (
	TitleFloorStep    = titleFloorStep
	TitleFloorBuckets = titleFloorBuckets
)

// UIDActs are the acts of the uid-carrying click table.
func UIDActs() []string {
	acts := make([]string, 0, len(uidActs))
	for act := range uidActs {
		acts = append(acts, act)
	}
	return acts
}
