package hc

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	"github.com/Dangerboi/tern-kata/internal/atomicfile"
)

// MaxResultBytes bounds a result file.
const MaxResultBytes = 64 << 10

// Result is the file the agent writes through `tern-kata worker report`. Step is empty for a prompt job. Status is
// "succeeded", "failed" or "needs-human".
type Result struct {
	RunUID  string `json:"run_uid"`
	Step    string `json:"step,omitempty"`
	Attempt int    `json:"attempt"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
	// Nonce is the launch nonce the worker gave the terminal; the worker compares it, ReadResult does not.
	Nonce string `json:"nonce,omitempty"`
}

func (r Result) validate() error {
	if r.RunUID == "" || r.Attempt < 1 {
		return errors.New("invalid result identity")
	}
	switch r.Status {
	case "succeeded", "failed", "needs-human":
	default:
		return fmt.Errorf("invalid result status %q", r.Status)
	}
	if !utf8.ValidString(r.Summary) {
		return errors.New("result summary is not valid UTF-8")
	}
	return nil
}

// ReadResult reads the result file at path: a regular file (a symlink is refused, not followed) of at most
// MaxResultBytes, valid UTF-8, naming this run, step and attempt, with a valid status. It also returns the raw bytes,
// which the caller digests to tell a changed result from an unchanged one.
func ReadResult(path, runUID, step string, attempt int) (Result, []byte, error) {
	link, err := os.Lstat(path)
	if err != nil {
		return Result{}, nil, err
	}
	if !link.Mode().IsRegular() {
		return Result{}, nil, fmt.Errorf("result %s is not a regular file", path)
	}
	f, err := openResult(path)
	if err != nil {
		return Result{}, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Result{}, nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(link, info) {
		return Result{}, nil, fmt.Errorf("result %s is not a regular file", path)
	}
	if info.Size() > MaxResultBytes {
		return Result{}, nil, fmt.Errorf("result %s exceeds %d bytes", path, MaxResultBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxResultBytes+1))
	if err != nil {
		return Result{}, nil, err
	}
	if len(raw) > MaxResultBytes || !utf8.Valid(raw) {
		return Result{}, nil, errors.New("result is too large or not valid UTF-8")
	}
	var r Result
	if err := json.Unmarshal(raw, &r); err != nil {
		return Result{}, nil, err
	}
	if r.RunUID != runUID || r.Step != step || r.Attempt != attempt {
		return Result{}, nil, errors.New("stale result identity")
	}
	if err := r.validate(); err != nil {
		return Result{}, nil, err
	}
	return r, raw, nil
}

// WriteResult validates r and replaces the file at path atomically with mode 0600.
func WriteResult(path string, r Result) error {
	if err := r.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if len(raw) > MaxResultBytes {
		return fmt.Errorf("result exceeds %d bytes", MaxResultBytes)
	}
	return atomicfile.Write(path, raw, atomicfile.Options{Mode: 0o600, Private: true})
}
