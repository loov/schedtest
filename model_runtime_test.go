package schedtest

import (
	"go/types"
	"math"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/modelruntime"
)

func TestAssertionPackages(t *testing.T) {
	named := func(path string) types.Type {
		pkg := types.NewPackage(path, "p")
		return types.NewNamed(types.NewTypeName(0, pkg, "T", nil), types.Typ[types.Int], nil)
	}
	a, b := named("a/p"), named("b/p")
	for _, tt := range []struct {
		from, to types.Type
		want     string
	}{
		{a, b, "interface conversion: interface {} is p.T, not p.T (types from different packages)"},
		{types.NewSlice(a), types.NewSlice(b), "interface conversion: interface {} is []p.T, not []p.T (types from different scopes)"},
		{types.NewPointer(a), types.NewPointer(b), "interface conversion: interface {} is *p.T, not *p.T (types from different scopes)"},
	} {
		v := executor{image: &image{modelExecution: &modelExecution{compiledProgram: new(compiledProgram)}}}
		v.values = [][]int64{nil, {v.table(tt.from), 0}}
		got := v.assertionError(types.Universe.Lookup("any").Type(), -stackBase-1, tt.to).text
		if got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

// A bug in the model runtime itself must not become a recoverable panic
// in the scenario, even when the arithmetic error has the same text.
func TestHostArithmeticPanic(t *testing.T) {
	var a analysis
	defer func() {
		if e := recover(); e == nil {
			t.Fatal("no host panic")
		} else if _, _, _, ok := a.recoverable(e); ok {
			t.Errorf("accepted host panic %v", e)
		}
	}()
	zero := 0
	_ = 1 / zero
}

func TestModelInstant(t *testing.T) {
	times := []modelruntime.Instant{{}, modelNow(1), modelNow(lastClock)}
	p := modelExecution{tuples: map[string]int64{}, values: [][]int64{nil}}
	words := []int64{0, timeAt(1), timeAt(lastClock)}
	for i, base := range times {
		for _, d := range []int64{math.MinInt64, -timeSplit, -1, 0, 1, timeSplit, math.MaxInt64} {
			if v, ok := base.Add(d); ok {
				if v.Sub(base) != d {
					t.Fatal(base, d, v)
				}
				word := p.addTime(words[i], d)
				if p.instant(word) != v.Ticks || (word >= timeSplit) != v.Clock {
					t.Fatal(base, d, v, word)
				}
				words = append(words, word)
				times = append(times, v)
			}
		}
	}
	for i, a := range times {
		for j, b := range times {
			n := p.subTime(words[i], words[j])
			if a.Sub(b) != n {
				t.Fatal(a, b, n)
			}
			if a.Before(b) != (n < 0) || a.After(b) != (n > 0) || a.Equal(b) != (n == 0) || a.Compare(b) != int(max(-1, min(1, n))) {
				t.Fatal(a, b, n)
			}
		}
	}
	if v, ok := modelNow(lastClock).Add(math.MaxInt64); !ok || v.Sub(modelNow(1)) != math.MaxInt64 || modelNow(1).Sub(v) != math.MinInt64 {
		t.Fatal(v, ok)
	}
	if _, ok := (modelruntime.Instant{}).Add(timeSplit); ok {
		t.Fatal("crossed zero range")
	}
	if _, ok := modelNow(1).Add(math.MinInt64); ok {
		t.Fatal("crossed clock range")
	}
}

func TestWakeCauses(t *testing.T) {
	h := newEventHistory()
	// Actor 0 waits in Cond.Wait. Before its Locker.Unlock returns it
	// receives a signal and then a channel handoff.
	for i, id := range []int{0, 1, 2} {
		h.begin(&Event{Step: i + 1, Choice: Choice{Actor: id}})
		if id != 0 {
			h.resume(0, 1)
		}
	}
	e := Event{Step: 4, Choice: Choice{Actor: 0}}
	h.begin(&e)
	if !slices.Equal(e.Causes, []int{1, 2, 3}) {
		t.Errorf("wake causes %v", e.Causes)
	}
	e.Step++
	h.begin(&e)
	if !slices.Equal(e.Causes, []int{4}) {
		t.Errorf("stale causes %v", e.Causes)
	}
}
