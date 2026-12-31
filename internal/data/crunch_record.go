package data

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sync"

	"github.com/Dangerboi/tern-kata/internal/guardedfile"
	"github.com/Dangerboi/tern-kata/internal/model"
	"github.com/Dangerboi/tern-kata/internal/worktree"
)

// CrunchRunsFile is in the state folder, beside teams.json, and holds one record per Crunch run that has not ended.
const CrunchRunsFile = "crunch.json"

// CrunchFile is the run records' path in the state folder state.
func CrunchFile(state string) string { return filepath.Join(state, CrunchRunsFile) }

type crunchDoc struct {
	Runs []model.CrunchRun `json:"runs"`

	Extra map[string]json.RawMessage `json:"-"`
}

type crunchRecords crunchDoc

var crunchDocFields = sync.OnceValue(func() map[string]bool { return model.JSONFieldNames(reflect.TypeFor[crunchRecords]()) })

func (d *crunchDoc) UnmarshalJSON(raw []byte) (err error) {
	d.Extra, err = model.UnmarshalKeepingExtra(raw, (*crunchRecords)(d), crunchDocFields())
	return err
}

func (d crunchDoc) MarshalJSON() ([]byte, error) {
	return model.MarshalWithExtra(crunchRecords(d), d.Extra)
}

// ErrNoCrunchRun is an update of a run that has no record: it ended, or never started.
var ErrNoCrunchRun = errors.New("there is no such Crunch run")

// CrunchRunExistsError refuses a second run of a Project; Run is the one that has a record.
type CrunchRunExistsError struct{ Run model.CrunchRun }

func (e *CrunchRunExistsError) Error() string {
	return fmt.Sprintf("Crunch is already %s in %s, on %s.", e.Run.State, e.Run.Project, e.Run.IssueRef)
}

// ReadCrunchRuns reads the run records at path; a missing file is no runs.
func ReadCrunchRuns(path string) ([]model.CrunchRun, error) {
	doc, err := readJSONDoc[crunchDoc](path)
	return doc.Runs, err
}

// updateCrunchDoc is a guarded read-change-write of the whole file. change may run more than once, each time on a fresh read; its
// error ends the update with nothing written.
func updateCrunchDoc(path string, change func(*crunchDoc) error) error {
	return updateJSONDoc(path, func(token guardedfile.Token) (crunchDoc, error) {
		doc, err := jsonDoc[crunchDoc](path, token)
		if err != nil {
			return crunchDoc{}, err
		}
		return doc, change(&doc)
	})
}

func (d *crunchDoc) index(uid string) int {
	return slices.IndexFunc(d.Runs, func(r model.CrunchRun) bool { return r.IssueUID == uid })
}

// UpdateCrunchRun lets change edit the run whose own Issue is uid and returns the run as written. change may run more than once,
// each time on the record as it is then, and must start its own results afresh; when it returns an error nothing is written.
func UpdateCrunchRun(path, uid string, change func(*model.CrunchRun) error) (model.CrunchRun, error) {
	var next model.CrunchRun
	err := updateCrunchDoc(path, func(doc *crunchDoc) error {
		i := doc.index(uid)
		if i < 0 {
			return ErrNoCrunchRun
		}
		if err := change(&doc.Runs[i]); err != nil {
			return err
		}
		next = doc.Runs[i]
		return nil
	})
	if err != nil {
		return model.CrunchRun{}, err
	}
	return next, nil
}

// AddCrunchRun records a new run. A Project of one daemon has at most one: a second is a *CrunchRunExistsError.
func AddCrunchRun(path string, run model.CrunchRun) error {
	return updateCrunchDoc(path, func(doc *crunchDoc) error {
		for _, have := range doc.Runs {
			// A record or a run without a daemon tag may be of any daemon.
			if have.ProjectID == run.ProjectID && (run.DaemonUID == "" || !model.OtherDaemon(have.DaemonUID, run.DaemonUID)) {
				return &CrunchRunExistsError{Run: have}
			}
		}
		doc.Runs = append(doc.Runs, run)
		return nil
	})
}

// RemoveCrunchRun drops the record of the run whose own Issue is uid. Of several callers exactly one is told true, with the
// record it removed.
func RemoveCrunchRun(path, uid string) (model.CrunchRun, bool, error) {
	var removed model.CrunchRun
	err := updateCrunchDoc(path, func(doc *crunchDoc) error {
		i := doc.index(uid)
		if i < 0 {
			return ErrNoCrunchRun
		}
		removed = doc.Runs[i]
		doc.Runs = slices.Delete(doc.Runs, i, i+1)
		return nil
	})
	switch {
	case errors.Is(err, ErrNoCrunchRun):
		return model.CrunchRun{}, false, nil
	case err != nil:
		return model.CrunchRun{}, false, err
	}
	return removed, true, nil
}

// crunchHolds says whether an Issue that a run of the state folder statePath holds has its worktree at dir, with the ref of the
// run's own Issue. Records that cannot be read count as holding it, with no ref: nothing may be removed on a guess.
func crunchHolds(statePath, dir string) (ref string, held bool) {
	runs, err := ReadCrunchRuns(CrunchFile(statePath))
	if err != nil {
		return "", true
	}
	for _, run := range runs {
		for _, t := range run.Issues {
			if t.Stage.Held() && t.Worktree != "" && worktree.SamePath(t.Worktree, dir) {
				return run.IssueRef, true
			}
		}
	}
	return "", false
}
