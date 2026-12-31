// Package piext holds tern-kata's pi extension: tern-kata-pi.ts, which runs tern-kata's omp extension in pi, so the rules for
// what an agent hears exist once.
package piext

import (
	_ "embed"
	"path/filepath"

	"github.com/Dangerboi/tern-kata/internal/data/ompext"
)

// Source is tern-kata-pi.ts, the file pi loads with -e.
//
//go:embed tern-kata-pi.ts
var Source []byte

const FileName = "tern-kata-pi.ts"

// Install puts the extension and the omp extension it imports under folder, in the two folders they have here, and returns the
// absolute path of the one pi loads.
func Install(folder string) (string, error) {
	omp, err := ompext.Install(filepath.Join(folder, "ompext"))
	if err != nil {
		return "", err
	}
	path := filepath.Join(filepath.Dir(filepath.Dir(omp)), "piext", FileName)
	return path, ompext.WriteChanged(path, Source)
}
