package schedtest

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SourceMutation changes one unambiguous occurrence in an existing Go file.
type SourceMutation struct {
	File, Before, After string
}

// Apply returns the changed source. It never writes to the checkout.
func (m SourceMutation) Apply() ([]byte, error) {
	src, err := os.ReadFile(m.File)
	if err != nil {
		return nil, err
	}
	// bytes.Count skips overlapping matches, so look for a second
	// match starting one byte after the first.
	at := bytes.Index(src, []byte(m.Before))
	if m.Before == "" || m.Before == m.After || at < 0 || bytes.Contains(src[at+1:], []byte(m.Before)) {
		return nil, fmt.Errorf("schedtest: expected one distinct edit of %q in %s", m.Before, m.File)
	}
	return bytes.Replace(src, []byte(m.Before), []byte(m.After), 1), nil
}

// MutationResult records the first failure and its reduced schedule.
// A nil Failure means the mutation survived this search.
type MutationResult struct {
	Stats   Stats
	Failure *Failure
}

// Run searches the changed source with the supplied scenario. Compile errors
// and invalid search options are errors, never evidence of detection.
func (m SourceMutation) Run(search func(ModelConfig) (Stats, error)) (MutationResult, error) {
	src, err := m.Apply()
	if err != nil {
		return MutationResult{}, err
	}
	path, err := filepath.Abs(m.File)
	if err != nil {
		return MutationResult{}, err
	}
	stats, err := search(ModelConfig{Overlay: map[string][]byte{path: src}})
	r := MutationResult{Stats: stats}
	if err != nil && !errors.As(err, &r.Failure) {
		return r, err
	}
	return r, nil
}
