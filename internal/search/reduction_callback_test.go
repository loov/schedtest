package search

import (
	"testing"
)

func TestCheckpointStoragePanic(t *testing.T) {
	for _, at := range []string{"initial", "step", "report"} {
		t.Run(at, func(t *testing.T) {
			var stepped bool
			m := Machine[int]{Actors: 1, Offer: func(s, _ int) (string, int) { return "go", 1 - s }, Resume: func(int, Choice) int { stepped = true; return 1 },
				StorageBytes: func() int64 {
					if stepped || at == "initial" {
						panic("account")
					}
					return 1
				}}
			cp := &Checkpoint{ID: "storage"}
			o := Options{Checkpoint: cp, MaxBytes: 10}
			if at == "report" {
				o.MaxBytes = 0
				o.Storage = func(StorageStats) { t.Fatal("reported invalid storage") }
			}
			if st, err := m.Explore(o); err == nil || st.Complete || cp.Done() {
				t.Errorf("complete %v, done %v, err %v", st.Complete, cp.Done(), err)
			}
			if _, err := cp.MarshalBinary(); err == nil {
				t.Error("saved failed checkpoint")
			}
			if _, err := m.Explore(Options{Checkpoint: cp}); err == nil {
				t.Error("resumed failed checkpoint")
			}
		})
	}
}
