package schedtest

import (
	"math"
	"testing"
)

func TestModelInstant(t *testing.T) {
	times := []modelTime{{}, modelNow(1), modelNow(lastClock)}
	p := program{tuples: map[string]int64{}, values: [][]int64{nil}}
	words := []int64{0, timeAt(1), timeAt(lastClock)}
	for i, base := range times {
		for _, d := range []int64{math.MinInt64, -timeSplit, -1, 0, 1, timeSplit, math.MaxInt64} {
			if v, ok := base.Add(d); ok {
				if v.Sub(base) != d {
					t.Fatal(base, d, v)
				}
				word := p.addTime(words[i], d)
				if p.instant(word) != v.ticks || (word >= timeSplit) != v.clock {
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
	if _, ok := (modelTime{}).Add(timeSplit); ok {
		t.Fatal("crossed zero range")
	}
	if _, ok := modelNow(1).Add(math.MinInt64); ok {
		t.Fatal("crossed clock range")
	}
}
