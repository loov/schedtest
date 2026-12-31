package search

import (
	"errors"
	"fmt"
)

// Stats counts work across all paths, including steps repeated during replay.
type Stats struct {
	Runs, Steps int
	// States counts distinct states reached, including under Exhaustive.
	// ReductionDPOR counts expanded states except the initial state,
	// even when a cycle returns to it.
	// Value replay keeps no visited table and reports zero. A preemption
	// bound adds the last actor to the value search key. Native searches
	// count snapshots alone, including during replay with Scheduler.State.
	// Iterative reports the largest count in a single pass. If a later
	// pass stops early, it may have visited a different set of states.
	States   int
	Complete bool // false for a limited, failed or single-schedule run
	// BoundComplete means every path within the requested preemption
	// bound was checked. Complete can still be false if the bound cut paths.
	BoundComplete bool
	Replayed      bool // a schedule was requested explicitly or via -schedtest.replay
	// SymmetryDropped tells why the search did not use Options.Symmetry, or
	// repeated its work without it, or, with Complete false, why it may not
	// rely on it. The actors can differ in something that no check reads, so
	// it does not mean that the program is wrong.
	SymmetryDropped string
}

// StorageStats estimates retained payload in bytes. It excludes map
// overhead, allocator rounding and temporary search stacks.
type StorageStats struct {
	Snapshots   int64 // interned program data and saved images
	Orbits      int64 // symmetry keys and visited bitmaps
	Transitions int64 // cached steps
}

// ErrStorageLimit means the machine exceeded Options.MaxBytes.
var ErrStorageLimit = errors.New("schedtest: snapshot storage limit exceeded")

// Read accounting outside the scenario failure boundary. Replay drops
// search budgets, so it cannot reproduce an accounting panic.
func readStorage(read func() int64) (used int64, err error) {
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("schedtest: StorageBytes: %v", PanicError(v))
		}
	}()
	return read(), nil
}

// Remember why accounting stopped a search. A check in the code under
// test can independently return ErrStorageLimit.
type storageBudget struct {
	read  func() int64
	limit int64
	full  bool
	err   error
}

func (b *storageBudget) check() error {
	if b == nil || b.limit == 0 {
		return nil
	}
	if b.err == nil {
		used, err := readStorage(b.read)
		b.err = err
		if used > b.limit {
			b.full, b.err = true, ErrStorageLimit
		}
	}
	return b.err
}

func (m *Machine[S]) limitStorage(storage *storageBudget) {
	check := m.Check
	m.Check = func(s S) error {
		if check != nil {
			if err := check(s); err != nil {
				return err
			}
		}
		return storage.check()
	}
}

func (m *Machine[S]) reportStorage(report func(StorageStats)) error {
	if m.bind.Storage != nil {
		snapshots, orbits, transitions := m.bind.Storage()
		report(StorageStats{snapshots, orbits, transitions})
		return nil
	}
	used, err := readStorage(m.StorageBytes)
	if err == nil {
		report(StorageStats{Snapshots: used})
	}
	return err
}
