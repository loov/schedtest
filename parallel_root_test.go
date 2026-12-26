package schedtest

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// lopsidedTree is a binary tree of the given depth below the first of two
// variants, and a leaf below the second. The root worker hands off the tree
// and is done at once. Each step takes a while.
func lopsidedTree(depth uint, work func()) Machine[uint64] {
	return Machine[uint64]{Actors: 1, Initial: 1,
		Offer: func(s uint64, _ int) (string, int) {
			if s == 3 || s >= 1<<(depth+1) {
				return "", 0
			}
			return "x", 2
		},
		Resume: func(s uint64, c Choice) uint64 { work(); return 2*s + uint64(c.Variant) },
	}
}

// BenchmarkRootEndsEarly shows whether the search still uses all its workers
// after the root has returned.
func BenchmarkRootEndsEarly(b *testing.B) {
	for _, workers := range []int{1, 2, 4} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			m := lopsidedTree(10, func() {
				for start := time.Now(); time.Since(start) < 10*time.Microsecond; {
				}
			})
			for b.Loop() {
				if st, err := m.Explore(Options{Workers: workers}); err != nil || !st.Complete {
					b.Fatal(st, err)
				}
			}
		})
	}
}

// TestRootSlot checks that another worker takes the place of the root when it
// returns, and that there are never more workers than asked for.
func TestRootSlot(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 4 {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	}
	for _, workers := range []int{2, 3, 4} {
		var active, most atomic.Int32
		small := make(chan struct{})
		m := lopsidedTree(7, func() {
			n := active.Add(1)
			for prev := most.Load(); n > prev && !most.CompareAndSwap(prev, n); prev = most.Load() {
			}
			time.Sleep(100 * time.Microsecond)
			active.Add(-1)
		})
		offer := m.Offer
		m.Offer = func(s uint64, i int) (string, int) {
			switch s {
			case 2:
				<-small // the root is past its other branch
				most.Store(0)
			case 3:
				close(small)
			}
			return offer(s, i)
		}
		st, err := m.Explore(Options{Workers: workers})
		if err != nil || !st.Complete || st.States != 256 {
			t.Fatalf("%d workers: %+v, %v", workers, st, err)
		}
		if n := int(most.Load()); n < 2 || n > workers {
			t.Errorf("%d workers: %d ran at once after the root returned", workers, n)
		}
	}
}
