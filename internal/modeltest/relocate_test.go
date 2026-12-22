package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

type benchPair struct {
	a, b *int
	n    int
}

func benchRead(p benchPair) int { return *p.a + p.n }

//schedtest:lockorder benchOuter.mu < benchInner.mu

type benchOuter struct{ mu sync.Mutex }
type benchInner struct {
	mu sync.Mutex
	n  int
}

// BenchmarkRelocate searches programs in which the collector traces packed
// structs and held locks. Most of them do not move.
func BenchmarkRelocate(b *testing.B) {
	programs := map[string]func(*schedtest.Scenario){
		// Structs with pointers wait in a channel while others allocate.
		"queue": func(s *schedtest.Scenario) {
			ch := make(chan benchPair, 6)
			for i := range 3 {
				s.Go("w", func(a *schedtest.Actor) {
					ch <- benchPair{new(int), new(int), i}
					a.Step("s")
					ch <- benchPair{new(int), nil, i}
				})
			}
			s.Go("r", func(a *schedtest.Actor) {
				sum := 0
				for range 6 {
					sum += benchRead(<-ch)
				}
				if sum != 6 {
					panic(sum)
				}
			})
		},
		// Structs with pointers in a map.
		"map": func(s *schedtest.Scenario) {
			var mu sync.Mutex
			m := map[int]benchPair{}
			for i := range 4 {
				s.Go("w", func(a *schedtest.Actor) {
					mu.Lock()
					m[i] = benchPair{new(int), new(int), i}
					mu.Unlock()
					a.Step("s")
					mu.Lock()
					*m[i].a += benchRead(m[i])
					mu.Unlock()
				})
			}
		},
		// Held locks, which a declared lock order records.
		"held": func(s *schedtest.Scenario) {
			var out benchOuter
			in := make([]benchInner, 2)
			for i := range 3 {
				s.Go("w", func(a *schedtest.Actor) {
					for range 2 {
						out.mu.Lock()
						in[i%2].mu.Lock()
						tmp := new(int)
						a.Step("both")
						*tmp++
						in[i%2].n += *tmp
						in[i%2].mu.Unlock()
						out.mu.Unlock()
					}
				})
			}
		},
	}
	for _, name := range []string{"queue", "map", "held"} {
		b.Run(name, func(b *testing.B) {
			m, err := schedtest.Compile(programs[name])
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			var states int
			for b.Loop() {
				st, err := m.Explore(schedtest.Options{})
				if err != nil {
					b.Fatal(err)
				}
				states = st.States
			}
			b.ReportMetric(float64(states), "states")
		})
	}
}
