package schedtest

import (
	"fmt"
	"reflect"
	"sync"
)

// The reference keeps a value per prefix. Its peer interns exact states
// independently and applies tracked mutations to its own copy. Both use
// the same generated actor functions, but only the peer depends on the
// write mask, array touches and undo log.
func bindComparison[S comparable](m *Machine[ModelState], src Machine[S], load func(ModelState) S) error {
	ops := src.Mutation
	if ops == nil || ops.Bind == nil || ops.Offer == nil || ops.Access == nil || ops.ApplyTracked == nil {
		return fmt.Errorf("schedtest: ModelCompare requires tracked mutations")
	}
	var peers dictionary[S]
	prefix := []uint32{peers.intern(src.Initial)}
	if msg := compareOffers(src, src.Initial, peers.values[prefix[0]]); msg != "" {
		return fmt.Errorf("schedtest: reference mismatch after setup: %s", msg)
	}
	views := src.observers()
	resume, check, storage := m.Resume, m.Check, m.StorageBytes
	var mu sync.Mutex
	mismatch := make(map[ModelState]Violation)
	m.StorageBytes = func() int64 {
		mu.Lock()
		defer mu.Unlock()
		stateBytes := int64(reflect.TypeFor[S]().Size())
		n := int64(len(peers.values))
		size := storage() + int64(len(prefix))*4 + n*stateBytes
		if peers.ids != nil {
			size += n * (stateBytes + 4)
		}
		return size
	}
	m.Resume = func(id ModelState, c Choice) ModelState {
		mu.Lock()
		defer mu.Unlock()
		peer, msg, fault := trackedStep(src, peers.values[prefix[id]], c)
		next := compareResume(resume, id, c, fault)
		key := peers.intern(peer)
		prefix = append(prefix, key)
		if msg == "" {
			want := load(next)
			got := peers.values[key]
			switch {
			case fault != nil:
				msg = "only tracked mutation panicked"
			case got != want:
				msg = "tracked mutation differs from Resume"
			default:
				// Stop at the same failing prefix as compact search.
				// A failed actor no longer needs a valid offer.
				err := check(next)
				if views.Check != nil && views.Check(&got) != err { //nolint:errorlint // Compare the exact result of the compiled step.
					msg = "check result"
				} else if err == nil {
					msg = compareOffers(src, want, got)
				}
			}
		}
		if msg != "" {
			mismatch[next] = Violation("reference mismatch: " + msg)
		}
		return next
	}
	m.Check = func(id ModelState) error {
		mu.Lock()
		defer mu.Unlock()
		if err := mismatch[id]; err != "" {
			return err
		}
		return check(id)
	}
	if terminal := m.Terminal; terminal != nil {
		m.Terminal = func(id ModelState) error {
			mu.Lock()
			defer mu.Unlock()
			peer := peers.values[prefix[id]]
			err := terminal(id)
			if views.Terminal(&peer) != err { //nolint:errorlint // Compare the exact result of the compiled step.
				return Violation("reference mismatch: terminal result")
			}
			return err
		}
	}
	return nil
}

// Preserve a matching panic, including the misuse of a dynamic choice
// count. A panic in just one transition is a disagreement.
func compareResume(resume func(ModelState, Choice) ModelState, id ModelState, c Choice, fault any) ModelState {
	defer func() {
		if p := recover(); p != nil {
			if same, err := comparePanics(p, fault); err != nil || !same {
				panic(contractViolation("reference mismatch: transition panic"))
			}
			panic(p)
		}
	}()
	return resume(id, c)
}

func compareOffers[S comparable](src Machine[S], want, got S) string {
	if src.Delay != nil && !sameClockStep(src.Delay(want), src.observers().Delay(&got)) {
		return "clock delay"
	}
	for actor := range src.Actors {
		x, n := src.Offer(want, actor)
		y, m := src.Mutation.Offer(&got, actor)
		if n != m || x != y {
			return fmt.Sprintf("actor %d readiness", actor)
		}
	}
	return ""
}

// A fresh journal makes an arbitrary manual resume independent of the
// previous call. The peer retains the successor before testing rollback.
func trackedStep[S comparable](src Machine[S], before S, c Choice) (next S, msg string, fault any) {
	defer func() { fault = recover() }()
	s := before
	var j Journal
	ops := src.Mutation
	ops.Bind(&j, &s)
	fields := len(j.ids) - src.Actors
	if fields < 0 {
		return before, "missing actor frames", nil
	}
	a := Access{Unknown: true}
	if c.Actor >= 0 {
		a = ops.Access(&s, c.Actor)
	}
	if !a.Unknown && !a.Probe && a.Write>>fields != 0 {
		return before, "write mask exceeds world parts", nil
	}
	ops.ApplyTracked(&s, c, &j)
	j.updateStep(a, c, fields, ops.SharedFrames)
	if err := j.audit(); err != nil {
		return s, err.Error(), nil
	}
	next = s
	j.rollback(0, 0)
	if s != before {
		return next, "rollback did not restore the state", nil
	}
	if err := j.audit(); err != nil {
		return next, err.Error(), nil
	}
	return next, "", nil
}
