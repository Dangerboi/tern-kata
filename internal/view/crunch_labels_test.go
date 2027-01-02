package view_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Dangerboi/tern-kata/internal/model"
)

// The line under the Label field is there in every state, so the fields below it never move as the labels arrive.
func TestTheCrunchCardAlwaysDrawsItsLabelLine(t *testing.T) {
	many := strings.Fields("a1 a2 a3 a4 a5 a6 a7 a8 a9")
	for name, tc := range map[string]struct {
		labels []string
		err    error
		typed  string
		picked string
		want   string
	}{
		"unread":      {want: "Reading the Project's labels"},
		"failed":      {labels: []string{}, err: errors.New("down"), want: "The Project's labels could not be read: down"},
		"no labels":   {labels: []string{}, want: "This Project has no labels."},
		"none fits":   {labels: []string{"bug"}, typed: "x", want: "No label of this Project starts with that."},
		"some fit":    {labels: []string{"ui", "build", "bug"}, typed: "b", want: "bug, build"},
		"many":        {labels: many, want: "a1, a2, a3, a4, a5, a6 and 3 more"},
		"many, moved": {labels: many, picked: "a9", want: "a8, a9 and 7 more"},
	} {
		m := selectedFirst()
		m.Crunch.Open, m.Crunch.Field, m.Crunch.ProjectID, m.Crunch.Project = true, model.CrunchCardLabel, 7, "work"
		m.Crunch.Labels, m.Crunch.LabelsErr, m.Crunch.Values.Label, m.Crunch.Suggestion = tc.labels, tc.err, tc.typed, tc.picked
		if lines := pickerNodes(t, m)["layer.crunch.completion"].P["lines"]; fmt.Sprint(lines) != "1" {
			t.Errorf("%s: lines %v, want 1, as a second line would move the fields below", name, lines)
		}
		if got := fmt.Sprint(text(pickerNodes(t, m)["layer.crunch.completion"])); !strings.Contains(got, tc.want) {
			t.Errorf("%s: %s, want %q", name, got, tc.want)
		}
	}
}
