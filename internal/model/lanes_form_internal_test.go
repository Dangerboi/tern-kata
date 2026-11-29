package model

import "testing"

func TestParseLanesRefusesPriorityLabels(t *testing.T) {
	for _, name := range []string{"p0", "P3", "p4", "priority:urgent", "Priority: high"} {
		if _, err := parseLanes("waiting, " + name); err == nil {
			t.Errorf("%q was accepted as a Lane", name)
		}
	}
	for _, name := range []string{"p5", "prio", "p10", "priority", "priority-high"} {
		lanes, err := parseLanes(name)
		if err != nil || len(lanes) != 1 {
			t.Errorf("%q: lanes %v, err %v", name, lanes, err)
		}
	}
}

func TestSharedLanesKeepsASavedPriorityLane(t *testing.T) {
	lanes, _, _, err := SharedLanes(map[string]any{"labels": []any{"p1", "waiting"}})
	if err != nil || len(lanes) != 2 || lanes[0] != "p1" {
		t.Errorf("lanes %v, err %v", lanes, err)
	}
}
