package search

import (
	"errors"
	"slices"
	"testing"
)

func TestWitnessStorageLimit(t *testing.T) {
	for _, mode := range []string{"search", "replay", "checkpoint"} {
		t.Run(mode, func(t *testing.T) {
			var used int64
			m := Machine[int]{bind: Bindings[int]{Goals: []Goal[int]{
				{"initial", func(s int) bool { return s == 0 }},
				{"two", func(s int) bool { return s == 2 }},
			}}, Actors: 1,
				Offer:        func(s, id int) (string, int) { return "go", min(1, 2-s) },
				Resume:       func(s int, c Choice) int { used++; return s + 1 },
				StorageBytes: func() int64 { return used },
			}
			var hits []string
			want := []string{"initial", "two"}
			o := Options{MaxBytes: 2, OnCover: func(w Witness) { hits = append(hits, w.Name) }}
			switch mode {
			case "checkpoint":
				o.Checkpoint = &Checkpoint{ID: "witness"}
			case "replay":
				o.Schedule = "0,0"
			}
			st, err := m.Explore(o)
			if mode == "replay" {
				// Single schedules ignore search budgets.
				if err != nil || !slices.Equal(hits, want) || !st.Replayed {
					t.Fatalf("replay: %v hits %+v: %v", hits, st, err)
				}
				return
			}
			if !errors.Is(err, ErrStorageLimit) || st.Complete || st.BoundComplete || used != 3 || len(hits) != 0 {
				t.Fatalf("used %v hits %v %+v: %v", used, hits, st, err)
			}
			if cp := o.Checkpoint; cp != nil {
				data, err := cp.MarshalBinary()
				if err != nil || cp.Done() {
					t.Fatal(cp.Done(), err)
				}
				o.Checkpoint = &Checkpoint{ID: cp.ID}
				if err := o.Checkpoint.UnmarshalBinary(data); err != nil || o.Checkpoint.Done() {
					t.Fatal(err)
				}
			}
			o.MaxBytes = 7
			st, err = m.Explore(o)
			if err != nil || !slices.Equal(hits, want) || o.Checkpoint != nil && (!o.Checkpoint.Done() || st.Steps != 0) {
				t.Fatalf("resume: %v hits %+v: %v", hits, st, err)
			}
		})
	}
}
