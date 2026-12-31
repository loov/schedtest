package slices

import (
	"testing"

	"github.com/loov/schedtest/native"

	"github.com/loov/schedtest"
)

// Compare complete choices rather than just path counts. A trie lets
// the goroutines and the value search enumerate paths in any order.
func checkNativeTraces(t *testing.T, setup func(*schedtest.Scenario), m interface {
	Explore(schedtest.Options) (schedtest.Stats, error)
}) {
	t.Helper()
	type prefix struct {
		children map[schedtest.Choice]*prefix
		paths    int
	}
	var root prefix
	native, err := native.Explore(t, setup, schedtest.Options{Exhaustive: true, Trace: func(path []schedtest.Choice) {
		p := &root
		for _, c := range path {
			if p.children == nil {
				p.children = map[schedtest.Choice]*prefix{}
			}
			if p.children[c] == nil {
				p.children[c] = new(prefix)
			}
			p = p.children[c]
		}
		p.paths++
	}})
	if err != nil || !native.Complete {
		t.Fatal(native, err)
	}
	got, err := m.Explore(schedtest.Options{Exhaustive: true, Trace: func(path []schedtest.Choice) {
		p := &root
		for _, c := range path {
			p = p.children[c]
			if p == nil {
				t.Errorf("unexpected prefix in %v", path)
				return
			}
		}
		p.paths--
		if p.paths < 0 {
			t.Errorf("unexpected path %v", path)
		}
	}})
	if err != nil || !got.Complete || got.Runs != native.Runs {
		t.Fatal(native, got, err)
	}
}
