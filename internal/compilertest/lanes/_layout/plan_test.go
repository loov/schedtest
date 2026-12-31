package lanes

import (
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

// Store each actor as one of five possible states. Sorting those
// states gives the symmetry classes independently of the emitted layout.
type referenceState struct {
	sum     int
	workers [4]int
}

const (
	startWorker = iota
	chooseValue
	addZero
	addOne
	finished
)

func referenceMachine(addLabel string) schedtest.Machine[referenceState] {
	return schedtest.Machine[referenceState]{
		Actors: 4,
		Offer: func(s referenceState, i int) (string, int) {
			switch s.workers[i] {
			case startWorker:
				return "worker", 1
			case chooseValue:
				return "value", 2
			case addZero, addOne:
				return addLabel, 1
			}
			return "", 0
		},
		Resume: func(s referenceState, c schedtest.Choice) referenceState {
			i := c.Actor
			switch s.workers[i] {
			case startWorker:
				s.workers[i] = chooseValue
			case chooseValue:
				s.workers[i] = addZero + c.Variant
			case addZero, addOne:
				s.sum += s.workers[i] - addZero
				s.workers[i] = finished
			}
			return s
		},
		Representative: func(s referenceState, i int) bool {
			return !slices.Contains(s.workers[:i], s.workers[i])
		},
		Canonical: func(s referenceState) referenceState {
			slices.Sort(s.workers[:])
			return s
		},
	}
}

func TestCollectPlan(t *testing.T) {
	checkPlan(t, "add", snapshot_Collect_machineSSA(), func(s snapshot_Collect_worldSSA, i int) (int, int) { return s.Shared.X1, s.Shared.X0[i] })
}
func TestCallbackCollectPlan(t *testing.T) {
	checkPlan(t, "add", snapshot_CallbackCollect_machineSSA(), func(s snapshot_CallbackCollect_worldSSA, i int) (int, int) { return s.Shared.X1, s.Shared.X0[i] })
}
func TestLockedCollectPlan(t *testing.T) {
	checkPlan(t, "lock", snapshot_LockedCollect_machineSSA(), func(s snapshot_LockedCollect_worldSSA, i int) (int, int) { return s.Shared.X2, s.Shared.X1[i] })
}

// read returns the sum and saved contribution for one worker.
func checkPlan[S comparable](t *testing.T, label string, f schedtest.Machine[S], read func(S, int) (int, int)) {
	p := referenceMachine(label)
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Symmetry: true}, {Symmetry: true, Compact: true, Audit: true}} {
		want, err := p.Explore(schedtest.Options{Symmetry: opts.Symmetry})
		if err != nil || !want.Complete || want.SymmetryDropped != "" {
			t.Fatal(opts, want, err)
		}
		got, err := f.Explore(opts)
		if err != nil || got != want {
			t.Fatal(opts, got, want, err)
		}
	}
	// Check the saved contribution for each worker before symmetry reduction.
	queue := []referenceState{p.Initial}
	fixed := map[referenceState]S{p.Initial: f.Initial}
	plan := map[S]referenceState{f.Initial: p.Initial}
	classes := map[referenceState]S{}
	reverse := map[S]referenceState{}
	edges := 0
	for len(queue) > 0 {
		a := queue[0]
		queue = queue[1:]
		b := fixed[a]
		ca, cb := p.Canonical(a), f.Canonical(b)
		if old, ok := classes[ca]; ok && old != cb {
			t.Fatal("lost symmetry", a, b)
		}
		if old, ok := reverse[cb]; ok && old != ca {
			t.Fatal("extra symmetry", a, b)
		}
		classes[ca], reverse[cb] = cb, ca
		for i := range p.Actors {
			value := 0
			if a.workers[i] == addOne {
				value = 1
			}
			sum, slot := read(b, i)
			if sum != a.sum || value != slot || p.Representative(a, i) != f.Representative(b, i) {
				t.Fatal(i, a, b)
			}
			l, n := p.Offer(a, i)
			label, count := f.Offer(b, i)
			if n != count || n != 0 && l != label {
				t.Fatal(i, l, n, label, count)
			}
			for v := range n {
				edges++
				c := schedtest.Choice{Actor: i, Label: l, Variant: v}
				x, y := p.Resume(a, c), f.Resume(b, c)
				if old, ok := fixed[x]; ok {
					if old != y {
						t.Fatal("lost merge", x, y)
					}
					continue
				}
				if _, ok := plan[y]; ok {
					t.Fatal("extra merge", x, y)
				}
				fixed[x], plan[y] = y, x
				queue = append(queue, x)
			}
		}
	}
	if len(fixed) != 1125 || edges != 4000 || len(classes) != 126 {
		t.Fatal(len(fixed), edges, len(classes))
	}
	if f.Check != nil {
		for _, s := range fixed {
			if err := f.Check(s); err != nil {
				t.Fatal(s, err)
			}
		}
	}
}
