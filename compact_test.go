package schedtest

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// tableState keeps the read-only table beside the running sum so copying a
// state must copy both.
type tableState struct {
	Data [512]int
	Sum  int
	Done [10]bool
}

// tableMachine lets each actor add one table entry to a shared sum.
func tableMachine() Machine[tableState] {
	offer := func(s *tableState, id int) (string, int) {
		if s.Done[id] {
			return "", 0
		}
		return "add", 1
	}
	apply := func(s *tableState, c Choice) { s.Sum += s.Data[c.Actor]; s.Done[c.Actor] = true }
	m := Machine[tableState]{Actors: 10,
		Offer:  func(s tableState, id int) (string, int) { return offer(&s, id) },
		Resume: func(s tableState, c Choice) tableState { apply(&s, c); return s },
		Mutation: &Mutation[tableState]{Offer: offer, Apply: apply,
			Bind: func(j *Journal, s *tableState) {
				TrackPart(j, &s.Data)
				TrackPart(j, &s.Sum)
				for i := range s.Done {
					TrackPart(j, &s.Done[i])
				}
			},
			Access: func(*tableState, int) Access { return Access{Read: 1, Write: 2} },
		},
	}
	for i := range m.Initial.Data {
		m.Initial.Data[i] = i + 1
	}
	return m
}

// TestLargeWorld compares the sums and search counts from copying and undoing
// table updates.
func TestLargeWorld(t *testing.T) {
	m := tableMachine()
	var values []int
	m.Check = func(s tableState) error { values = append(values, s.Sum); return nil }
	want := m.Search(t, Options{})
	sums := values
	values = nil
	got := m.Search(t, Options{Compact: true})
	if got != want || got.States != 1023 || got.Steps != 5120 || !slices.Equal(sums, values) {
		t.Fatal(got, want)
	}
}

func TestCompactLane(t *testing.T) {
	var j Journal
	frames := [2]byte{1, 2}
	rows := [2]int{10, 20}
	for i := range frames {
		TrackLane(&j, &frames[i], &rows[i])
	}
	seen := map[uint32]bool{}
	for i := range 12 {
		mark, hash := len(j.undo), j.hash
		// Different row values at the same pause need distinct IDs.
		frames[1], rows[1] = 3, i
		j.updateStep(Access{}, Choice{Actor: 1}, 0, false)
		if len(j.undo) != mark+1 || j.audit() != nil || seen[j.ids[1]] {
			t.Fatalf("missed row %d", i)
		}
		seen[j.ids[1]] = true
		j.rollback(mark, hash)
		if frames[1] != 2 || rows[1] != 20 || j.audit() != nil {
			t.Fatalf("rollback: %v %v", frames, rows)
		}
	}
	rows[0]++
	j.updateStep(Access{}, Choice{Actor: 1}, 0, false)
	if j.audit() == nil {
		t.Fatal("missed write to another actor's row")
	}
}

func TestCompactSharedFrames(t *testing.T) {
	m := tableMachine()
	apply := func(s *tableState, c Choice) {
		s.Done[c.Actor] = true
		s.Done[(c.Actor+1)%len(s.Done)] = true
		s.Sum += s.Data[c.Actor]
	}
	m.Resume = func(s tableState, c Choice) tableState { apply(&s, c); return s }
	m.Mutation.Apply = apply
	m.Mutation.Access = func(*tableState, int) Access { return Access{Unknown: true} }
	want := m.Search(t, Options{})
	if _, err := m.Explore(Options{Compact: true, Audit: true}); err == nil {
		t.Fatal("audit missed an undeclared update to another actor")
	}
	m.Mutation.SharedFrames = true
	if got := m.Search(t, Options{Compact: true, Audit: true}); got != want {
		t.Fatal(got, want)
	}
}

// BenchmarkTable measures the cost of saving changes to a world dominated by a
// read-only table.
func BenchmarkTable(b *testing.B) {
	m := tableMachine()
	for _, name := range []string{"copy", "compact"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				m.Search(b, Options{Compact: name == "compact", ExpectedStates: 1023})
			}
		})
	}
}

// TestAuditUndeclaredWrite checks that the audit catches a sum update missing
// from the write mask.
func TestAuditUndeclaredWrite(t *testing.T) {
	m := tableMachine()
	m.Mutation.Access = func(*tableState, int) Access { return Access{} }
	_, err := m.Explore(Options{Compact: true, Audit: true})
	if err == nil {
		t.Fatal("missed undeclared Sum write")
	}
	planBug(t, err)
}

// TestIndexedJournal compares rollback of individual array writes with copying
// the whole state.
func TestIndexedJournal(t *testing.T) {
	m := tableMachine()
	if _, err := m.Explore(Options{Rescan: true}); err == nil {
		t.Fatal("rescan accepted without a journal")
	}
	m.Actors = 5
	m.Mutation.Bind = func(j *Journal, s *tableState) {
		TrackArray(j, s.Data[:])
		TrackPart(j, &s.Sum)
		for i := range m.Actors {
			TrackPart(j, &s.Done[i])
		}
	}
	m.Mutation.Access = func(*tableState, int) Access { return Access{Write: 1} }
	m.Mutation.Apply = func(s *tableState, c Choice) { s.Data[c.Actor]++; s.Data[511] -= c.Actor; s.Done[c.Actor] = true }
	m.Mutation.ApplyTracked = func(s *tableState, c Choice, j *Journal) {
		j.Touch(0, c.Actor)
		j.Touch(0, 511)
		m.Mutation.Apply(s, c)
	}
	m.Resume = func(s tableState, c Choice) tableState { m.Mutation.Apply(&s, c); return s }
	want := m.Search(t, Options{})
	if st := m.Search(t, Options{Compact: true, Audit: true}); st != want {
		t.Fatal(st, want)
	}
}

// TestAuditMissedTouch checks what happens to a step that changes two array
// elements and calls Touch for only one. The journal then does not rescan the
// array, so a plain search can take different states for the same one. Audit
// has to report it. Touching both or neither is correct.
func TestAuditMissedTouch(t *testing.T) {
	type state struct {
		Data [4]int
		Done bool
	}
	for _, tt := range []struct {
		name    string
		touched []int
		missed  bool
	}{
		{"both", []int{0, 2}, false},
		{"twice", []int{2, 0, 2}, false},
		{"neither", nil, false},
		{"first", []int{0}, true},
		{"second", []int{2}, true},
		{"unchanged element", []int{1}, true},
	} {
		m := Machine[state]{Actors: 1,
			Offer: func(s state, _ int) (string, int) {
				if s.Done {
					return "", 0
				}
				return "write", 2
			},
			// Only the second element tells the variants apart.
			Resume: func(s state, c Choice) state {
				s.Data[0], s.Data[2], s.Done = 1, 1+c.Variant, true
				return s
			},
		}
		m.Mutation = &Mutation[state]{
			Bind:   func(j *Journal, s *state) { TrackArray(j, s.Data[:]); TrackPart(j, &s.Done) },
			Offer:  func(s *state, i int) (string, int) { return m.Offer(*s, i) },
			Access: func(*state, int) Access { return Access{Write: 1} },
			ApplyTracked: func(s *state, c Choice, j *Journal) {
				for _, i := range tt.touched {
					j.Touch(0, i)
				}
				*s = m.Resume(*s, c)
			},
		}
		// Full scans must distinguish both variants, even with partial
		// hints and no untracked Apply. The next search must use Touch.
		rescanned, err := m.Explore(Options{Compact: true, Rescan: true, Audit: true, Verify: true})
		if err != nil || rescanned.States != 2 || !rescanned.Complete {
			t.Fatalf("%s: rescan %+v, %v", tt.name, rescanned, err)
		}
		_, err = m.Explore(Options{Compact: true, Audit: true})
		if !tt.missed {
			st, plain := m.Explore(Options{Compact: true})
			if err != nil || plain != nil || st.States != 2 {
				t.Errorf("%s: %+v, %v, audit %v", tt.name, st, plain, err)
			}
			continue
		}
		planBug(t, err)
		if !strings.Contains(err.Error(), "Touch") {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

// TestAuditOmittedChoice checks that the audit detects an enabled step missing
// from the compact plan.
func TestAuditOmittedChoice(t *testing.T) {
	m := tableMachine()
	m.Mutation.Offer = func(*tableState, int) (string, int) { return "", 0 }
	_, err := m.Explore(Options{Compact: true, Audit: true})
	if err == nil {
		t.Fatal("missed an enabled step")
	}
	planBug(t, err)
}

// planBug checks that a compact plan disagreeing with its machine is reported
// as a plain error. Replaying the path runs Resume, not the plan, so a
// Failure would point at a schedule that passes.
func planBug(t *testing.T, err error) {
	t.Helper()
	if _, ok := errors.AsType[*Failure](err); ok || err == nil || !strings.Contains(err.Error(), "compact plan") {
		t.Fatalf("got %v, want a compact plan error", err)
	}
}

// TestCompactBindTooFewParts checks that Bind must register one frame per
// actor.
func TestCompactBindTooFewParts(t *testing.T) {
	m := tableMachine()
	m.Mutation.Bind = func(j *Journal, s *tableState) { TrackPart(j, &s.Sum) }
	_, err := m.Explore(Options{Compact: true})
	if err == nil {
		t.Fatal("accepted a Bind without actor frames")
	}
	planBug(t, err)
}

// wideState has more world fields than an access mask can name.
type wideState struct {
	World [70]int
	Done  [2]bool
}

// TestCompactWideWorld checks that writes to fields past bit 63 reach the
// visited table even when Access is known.
func TestCompactWideWorld(t *testing.T) {
	apply := func(s *wideState, c Choice) {
		s.World[66+c.Actor] = 1 + c.Actor + s.World[66+1-c.Actor]
		s.Done[c.Actor] = true
	}
	offer := func(s *wideState, id int) (string, int) {
		if s.Done[id] {
			return "", 0
		}
		return "write", 1
	}
	m := Machine[wideState]{Actors: 2,
		Offer:  func(s wideState, id int) (string, int) { return offer(&s, id) },
		Resume: func(s wideState, c Choice) wideState { apply(&s, c); return s },
		Mutation: &Mutation[wideState]{Offer: offer, Apply: apply,
			Bind: func(j *Journal, s *wideState) {
				for i := range s.World {
					TrackPart(j, &s.World[i])
				}
				for i := range s.Done {
					TrackPart(j, &s.Done[i])
				}
			},
			Access: func(*wideState, int) Access { return Access{} },
		},
	}
	want := m.Search(t, Options{})
	if got := m.Search(t, Options{Compact: true, Audit: true}); got != want {
		t.Fatal(got, want)
	}
}

// counterState gives each actor a private counter and shares a running sum.
type counterState struct {
	Sum   int
	Count [3]int
}

// TestCompactSymmetry checks a hand-written Canonical in place against the
// same symmetry search on copied states.
func TestCompactSymmetry(t *testing.T) {
	offer := func(s *counterState, id int) (string, int) {
		if s.Count[id] == 2 {
			return "", 0
		}
		return "inc", 1
	}
	apply := func(s *counterState, c Choice) { s.Count[c.Actor]++; s.Sum++ }
	m := Machine[counterState]{Actors: 3,
		Offer:  func(s counterState, id int) (string, int) { return offer(&s, id) },
		Resume: func(s counterState, c Choice) counterState { apply(&s, c); return s },
		Canonical: func(s counterState) counterState {
			slices.Sort(s.Count[:])
			return s
		},
		Mutation: &Mutation[counterState]{Offer: offer, Apply: apply,
			Bind: func(j *Journal, s *counterState) {
				TrackPart(j, &s.Sum)
				for i := range s.Count {
					TrackPart(j, &s.Count[i])
				}
			},
			Access: func(*counterState, int) Access { return Access{Read: 1, Write: 1} },
		},
	}
	full := m.Search(t, Options{})
	want := m.Search(t, Options{Symmetry: true})
	got := m.Search(t, Options{Compact: true, Symmetry: true, Audit: true})
	if got != want || got.States >= full.States {
		t.Fatal(full, want, got)
	}
}

// TestCompactNegativeCount checks who gets the blame for a negative variant
// count. The machine's own Offer is the caller's mistake, and a mutation that
// returns one alone disagrees with its machine.
func TestCompactNegativeCount(t *testing.T) {
	for _, audit := range []bool{false, true} {
		m := tableMachine()
		m.Mutation.Offer = func(*tableState, int) (string, int) { return "add", -1 }
		_, err := m.Explore(Options{Compact: true, Audit: audit})
		if _, ok := errors.AsType[*planError](err); !ok || !strings.Contains(err.Error(), `offer for actor 0 is "add"/-1, expected "add"/1`) {
			t.Errorf("audit %v: mutation ended with %v", audit, err)
		}
		m.Offer = func(tableState, int) (string, int) { return "add", -1 }
		_, err = m.Explore(Options{Compact: true, Audit: audit})
		if f, ok := errors.AsType[*Failure](err); !ok || !strings.Contains(f.Cause.Error(), "negative variant count for actor 0") {
			t.Errorf("audit %v: machine ended with %v", audit, err)
		}
	}
}

// Invalid bits can point into an actor frame or past the journal.
func TestCompactWriteMask(t *testing.T) {
	for _, write := range []uint64{1 << 2, 1 << 63} {
		for _, audit := range []bool{false, true} {
			m := tableMachine()
			m.Mutation.Access = func(*tableState, int) Access { return Access{Write: write | 2} }
			_, err := m.Explore(Options{Compact: true, Audit: audit})
			planBug(t, err)
		}
	}
}

func TestCompactIncompletePlan(t *testing.T) {
	for i := range 4 {
		m := tableMachine()
		switch i {
		case 0:
			m.Mutation.Offer = nil
		case 1:
			m.Mutation.Bind = nil
		case 2:
			m.Mutation.Access = nil
		case 3:
			m.Mutation.Apply = nil
		}
		if _, err := m.Explore(Options{Compact: true}); err == nil || !strings.Contains(err.Error(), "mutation plan") {
			t.Error(i, err)
		}
	}
}

func TestPanicStateCounts(t *testing.T) {
	for _, opts := range []Options{{Compact: true}, {Checkpoint: &Checkpoint{ID: "trace"}}} {
		opts.Trace = func([]Choice) { panic("trace") }
		st, err := tableMachine().Explore(opts)
		if !has[*panicFailure](err) || st.States == 0 {
			t.Errorf("compact %t: %d states, %v", opts.Compact, st.States, err)
		}
	}
}

func TestCompactPlanPanic(t *testing.T) {
	for name, change := range map[string]func(*Mutation[tableState]){
		"bind":   func(p *Mutation[tableState]) { p.Bind = func(*Journal, *tableState) { panic("bind") } },
		"offer":  func(p *Mutation[tableState]) { p.Offer = func(*tableState, int) (string, int) { panic("offer") } },
		"access": func(p *Mutation[tableState]) { p.Access = func(*tableState, int) Access { panic("access") } },
		"apply":  func(p *Mutation[tableState]) { p.Apply = func(*tableState, Choice) { panic("apply") } },
		"tracked": func(p *Mutation[tableState]) {
			p.ApplyTracked = func(_ *tableState, _ Choice, j *Journal) { j.Touch(-1, 0) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := tableMachine()
			change(m.Mutation)
			for _, audit := range []bool{false, true} {
				_, err := m.Explore(Options{Compact: true, Audit: audit})
				planBug(t, err)
			}
		})
	}
	m := tableMachine()
	m.Mutation.Apply = func(*tableState, Choice) { panic("both") }
	m.Resume = func(tableState, Choice) tableState { panic("both") }
	_, err := m.Explore(Options{Compact: true})
	if !has[*Failure](err) || !has[*panicFailure](err) {
		t.Fatal(err)
	}
}

func TestCompactPanicAgreement(t *testing.T) {
	type text string
	for _, opt := range []Options{{Compact: true}, {Compact: true, Audit: true}, {Compact: true, Verify: true}} {
		for _, payload := range []any{"different", text("same"), []int{1}} {
			m := tableMachine()
			m.Mutation.Apply = func(*tableState, Choice) { panic(payload) }
			m.Resume = func(tableState, Choice) tableState { panic("same") }
			_, err := m.Explore(opt)
			planBug(t, err)
		}
	}
	// The same payload at a different step doesn't validate the plan.
	m := tableMachine()
	apply := m.Mutation.Apply
	m.Mutation.Apply = func(s *tableState, c Choice) {
		if s.Done[0] {
			panic("same")
		}
		apply(s, c)
	}
	m.Resume = func(tableState, Choice) tableState { panic("same") }
	_, err := m.Explore(Options{Compact: true})
	planBug(t, err)

	m.Mutation.Apply = func(*tableState, Choice) { panic([]int{1}) }
	m.Resume = func(tableState, Choice) tableState { panic([]int{1}) }
	_, err = m.Explore(Options{Compact: true})
	if !has[*Failure](err) || !has[*panicFailure](err) {
		t.Fatal(err)
	}
}

func TestCompactPanicValues(t *testing.T) {
	short := func() { i := -1; _ = []int{1}[i] }
	long := func() { i := -1; _ = []int{1, 2}[i] }
	f := func() {}
	fn := func() { panic(f) }
	nan := func() { panic(math.NaN()) }
	for _, opt := range []Options{{Compact: true}, {Compact: true, Audit: true}, {Compact: true, Verify: true}} {
		for _, test := range []struct {
			name          string
			apply, resume func()
		}{
			{"different", short, long},
			{"same", short, short},
			{"function", fn, fn},
			{"nan", nan, nan},
		} {
			m := tableMachine()
			m.Mutation.Apply = func(*tableState, Choice) { test.apply() }
			m.Resume = func(tableState, Choice) tableState { test.resume(); return tableState{} }
			_, err := m.Explore(opt)
			switch test.name {
			case "different":
				planBug(t, err)
			case "same":
				if !has[*Failure](err) || !has[*panicFailure](err) {
					t.Fatal(err)
				}
			default:
				if !errors.Is(err, errPanicComparison) || has[*Failure](err) {
					t.Errorf("%s: %v", test.name, err)
				}
			}
		}
	}
}

// TestAuditClock checks missing, extra and mistimed clock offers, including
// the offer after the first tick.
func TestAuditClock(t *testing.T) {
	m := Machine[int]{
		Offer:  func(int, int) (string, int) { return "", 0 },
		Resume: func(int, Choice) int { return 1 },
		Delay:  func(s int) time.Duration { return time.Duration(1-s) * time.Second },
		Mutation: &Mutation[int]{
			Bind:   func(j *Journal, s *int) { TrackPart(j, s) },
			Offer:  func(*int, int) (string, int) { return "", 0 },
			Access: func(*int, int) Access { return Access{} },
			Apply:  func(s *int, _ Choice) { *s = 1 },
		},
	}
	for _, delays := range [][2]time.Duration{{0, 0}, {2 * time.Second, 0}, {time.Second, time.Second}, {time.Second, 0}, {time.Second, -1}} {
		m.BindObservers(Observers[int]{Delay: func(s *int) time.Duration { return delays[*s] }})
		stats, err := m.Explore(Options{Compact: true, Audit: true})
		same := delays[0] == time.Second && delays[1] <= 0
		if match := compareOffers(m, 0, 0) == "" && compareOffers(m, 1, 1) == ""; match != same {
			t.Errorf("compareOffers for %v matched = %v", delays, match)
		}
		if same {
			if err != nil || stats.Steps != 1 || !stats.Complete {
				t.Fatal(stats, err)
			}
		} else {
			planBug(t, err)
		}
	}
}

// A successful mutation followed by a panic from the reference callback
// is a disagreement. Repeating the reference only repeats that panic.
func TestCompactReferencePanic(t *testing.T) {
	for _, name := range []string{"Offer", "Delay", "Resume"} {
		t.Run(name, func(t *testing.T) {
			m := tableMachine()
			switch name {
			case "Offer":
				m.Offer = func(tableState, int) (string, int) { panic("copy only") }
			case "Delay":
				m.Delay = func(tableState) time.Duration { panic("copy only") }
				m.BindObservers(Observers[tableState]{Delay: func(*tableState) time.Duration { return 0 }})
			case "Resume":
				m.Resume = func(tableState, Choice) tableState { panic("copy only") }
			}
			_, err := m.Explore(Options{Compact: true, Audit: true})
			planBug(t, err)
		})
	}
}

// TestDictionaryIDs checks that interning a value again returns its original
// ID.
func TestDictionaryIDs(t *testing.T) {
	var d dictionary[int]
	for i := range 100 {
		for j := range i + 1 {
			if id := d.intern(j); int(id) != j || d.values[id] != j {
				t.Fatal(i, j, id)
			}
		}
	}
}

func TestCompactCapacity(t *testing.T) {
	m := tableMachine()
	_, err := m.Explore(Options{Compact: true, ExpectedStates: math.MaxInt})
	if err == nil || has[*Failure](err) || !strings.Contains(err.Error(), "ExpectedStates") {
		t.Fatalf("want ExpectedStates error, got %v", err)
	}
}

// A sibling offer can panic before beginStep has a chance to check the
// budget. The first path must be the only one counted and traced.
func TestMaxRunsBeforeSibling(t *testing.T) {
	for _, compact := range []bool{false, true} {
		for _, sibling := range []string{"actor", "delay", "none"} {
			m := tableMachine()
			pick := m.Actors - 1
			if sibling == "actor" {
				pick--
			}
			offer := func(s *tableState, id int) (string, int) {
				if s.Done[pick] {
					return "", 0
				}
				if id < pick {
					return "", 0
				}
				if id > pick {
					panic("offered sibling")
				}
				return "one", 1
			}
			m.Offer = func(s tableState, id int) (string, int) { return offer(&s, id) }
			m.Mutation.Offer = offer
			if sibling == "delay" {
				m.Delay = func(s tableState) time.Duration {
					if !s.Done[pick] {
						panic("offered delay")
					}
					return 0
				}
			}
			traces := 0
			stats, err := m.Explore(Options{Compact: compact, MaxRuns: 1, Trace: func([]Choice) { traces++ }})
			if err != nil || stats.Runs != 1 || traces != 1 || stats.Complete != (sibling == "none") {
				t.Errorf("compact=%t sibling=%s: %d traces, %+v, %v", compact, sibling, traces, stats, err)
			}
		}
	}
}
