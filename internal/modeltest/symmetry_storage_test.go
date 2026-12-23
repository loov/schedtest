package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestSymmetryStorage checks both the lane walk and the snapshot checker.
// Running the same search again must not charge the first checker's maps.
func TestSymmetryStorage(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){"Lanes": indexed, "Group": lostUpdate} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			var bytes int64
			opts := schedtest.Options{Symmetry: true, Storage: func(s schedtest.StorageStats) { bytes = s.Snapshots + s.Orbits + s.Transitions }}
			first, err := m.Explore(opts)
			if err != nil || !first.Complete || first.SymmetryDropped != "" || bytes == 0 {
				t.Fatal(first, bytes, err)
			}
			held := m.StorageBytes()
			opts.MaxBytes = bytes
			again, err := m.Explore(opts)
			if err != nil || again != first || bytes != opts.MaxBytes || held != m.StorageBytes() {
				t.Fatal(first, again, opts.MaxBytes, bytes, held, m.StorageBytes(), err)
			}
		})
	}
}
