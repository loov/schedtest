// Package command defines the exchange between test binaries and the schedtest
// command: the environment that the command sets and the failure records that
// the binaries write.
package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// Scheduling identifies which operations create choices.
type Scheduling string

const (
	Machine      Scheduling = "machine"
	Native       Scheduling = "native"
	Model        Scheduling = "model"
	SharedMemory Scheduling = "shared-memory"
)

// Record identifies the failing test, the schedule that reached it and the
// failure to expect on replay.
//
// A test binary writes Package as the directory it ran in, because it
// cannot know the import path. cmd/schedtest replaces it with the import
// path before saving the record, so saved failure files always hold an
// import path.
type Record struct {
	Package, Test, Schedule, Cause string
	Scheduling                     Scheduling
	PanicType                      string `json:",omitempty"`
	PanicOrigin                    string `json:",omitempty"`
	Benchmark                      bool   `json:",omitempty"`
	Requested                      string `json:",omitempty"` // schedule before minimization, only in reports
}

// JSON strings replace invalid UTF-8. Store those causes as byte slices
// so that distinct panic values stay distinct on replay.
type wireRecord struct {
	Version int
	Record
	CauseBytes []byte `json:",omitempty"`
}

const version = 2

// CheckScheduling rejects incompatible traces before any steps run.
func (r Record) CheckScheduling(current Scheduling) error {
	if r.Scheduling != current {
		return fmt.Errorf("saved %s schedule cannot run with %s scheduling; run explore again", r.Scheduling, current)
	}
	return nil
}

func (r Record) wire() wireRecord {
	w := wireRecord{Version: version, Record: r}
	if !utf8.ValidString(r.Cause) {
		w.CauseBytes, w.Cause = []byte(r.Cause), ""
	}
	return w
}

// Report writes r to a new file in dir, so that test binaries of several
// packages can run at once.
func (r Record) Report(dir string) error {
	file, err := os.CreateTemp(dir, "failure-*.json")
	if err == nil {
		err = errors.Join(json.NewEncoder(file).Encode(r.wire()), file.Close())
	}
	if err != nil {
		return r.Lost(err)
	}
	return nil
}

// Reported reads the records that test binaries wrote to dir. If it cannot
// read some of them, it returns the others with an error.
func Reported(dir string) ([]Record, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var records []Record
	var errs []error
	for _, file := range files {
		// An interrupted test can leave a record it did not write yet.
		if info, err := file.Info(); err == nil && info.Size() == 0 {
			continue
		}
		r, err := Load(filepath.Join(dir, file.Name()))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		records = append(records, r)
	}
	return records, errors.Join(errs...)
}

// Lost adds r to the error that keeps it from a file. The record would
// otherwise go with the temporary directory.
func (r Record) Lost(err error) error {
	data, _ := json.MarshalIndent(r.wire(), "", "  ") // strings always encode
	return lost(err, data)
}

func lost(err error, data []byte) error {
	return fmt.Errorf("%w\nfailure record:\n%s", err, data)
}

// Save writes r to a new file at path. If that fails, the error includes the
// record.
func (r Record) Save(path string) error {
	data, err := json.MarshalIndent(r.wire(), "", "  ")
	if err != nil {
		return err
	}
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		_, err = dst.Write(append(data, '\n'))
		if closeErr := dst.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			// The next run would refuse to replace a partial file.
			os.Remove(path)
		}
	}
	if err != nil {
		return lost(err, data)
	}
	return nil
}

// Load reads a failure record and checks its scheduling mode.
func Load(path string) (Record, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Record{}, err
	}
	var w wireRecord
	if err := json.Unmarshal(data, &w); err != nil {
		return Record{}, fmt.Errorf("%s: %w", path, err)
	}
	if w.Version != version {
		return Record{}, fmt.Errorf("%s: unsupported failure file version %d", path, w.Version)
	}
	switch w.Scheduling {
	case Machine, Native, Model, SharedMemory:
	default:
		return Record{}, fmt.Errorf("%s: unsupported scheduling %q", path, w.Scheduling)
	}
	if w.CauseBytes != nil {
		w.Cause = string(w.CauseBytes)
	}
	return w.Record, nil
}
