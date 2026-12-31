package schedtest

import (
	"bytes"
	"fmt"
	"path/filepath"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/search"
)

// SourceMutation changes one unambiguous occurrence in an existing Go file.
type SourceMutation struct {
	File, Before, After string
}

// Apply returns the changed source. It never writes to the checkout.
func (m SourceMutation) Apply() ([]byte, error) {
	src, err := gosource.Build{}.ReadFile(m.File)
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

// Config returns the overlay used by [SourceMutation.Run]. Pass the
// configuration to [RunWithVariants] to compile the edit before
// running the search in the test callback.
func (m SourceMutation) Config() (ModelConfig, error) {
	src, err := m.Apply()
	if err != nil {
		return ModelConfig{}, err
	}
	path, err := filepath.Abs(m.File)
	if err != nil {
		return ModelConfig{}, err
	}
	return ModelConfig{Overlay: map[string][]byte{path: src}}, nil
}

// MutationResult records the first failure and its reduced schedule.
// A nil Failure means the mutation survived this search.
type MutationResult struct {
	Stats   Stats
	Failure *Failure
}

// Run searches the changed source with the supplied scenario. Only a
// failure of the code under test, as for [Failure.Matches], or an unmet
// script expectation counts as detection. Compile errors, invalid search
// options, exceeded step limits, model limitations and script mistakes
// such as an unknown predicate are returned as errors.
func (m SourceMutation) Run(run func(ModelConfig) (Stats, error)) (MutationResult, error) {
	cfg, err := m.Config()
	if err != nil {
		return MutationResult{}, err
	}
	stats, err := run(cfg)
	r := MutationResult{Stats: stats}
	if err == nil {
		return r, nil
	}
	// A script's unmet expectation is a detection too.
	if f, ok := search.SearchFailure(err); ok && (search.ModelFailure(f.Cause) || f.Script != nil && f.Script.Missed) {
		r.Failure = f
		return r, nil
	}
	return r, err
}
