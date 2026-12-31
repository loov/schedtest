package snapshots

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

func TestStackLimit(t *testing.T) {
	// This call recurses without any intervening scheduling point.
	var s Increasing
	s.Resume(0, 0)
	if _, n := s.Offer(0); n != 0 || !strings.Contains(s.Actors[0].limit(), "call depth exceeds") || hasFault(&s.Actors[0]) {
		t.Fatalf("unbounded recursion: %+v", s)
	}
}

func TestSnapshot(t *testing.T) {
	var initial GuardedTree
	initial.Resume(0, 0)
	if label, n := initial.Offer(0); label != "depth" || n != 3 {
		t.Fatal(label, n)
	}
	for _, depth := range []int{1, 0, 2, 0} {
		s := initial
		s.Resume(0, depth)
		if label, n := s.Offer(0); label != "before" || n != 1 {
			t.Fatal(label, n)
		}
		s.Resume(0, 0)
		if _, n := s.Offer(0); n != 0 || s.Actors[0].Limited() != (depth > 0) || hasFault(&s.Actors[0]) {
			t.Fatalf("depth %d: %+v", depth, s)
		}
	}
}

func checkRecovery(t *testing.T, fault func() (string, string, bool), want string) {
	t.Helper()
	msg, _, assertion := fault()
	if assertion || want == "" && msg != "" || want != "" && !strings.HasSuffix(msg, want) {
		t.Fatal(msg, want)
	}
}

func TestFaults(t *testing.T) {
	for exit, want := range []string{"", "panic: 7", "panic: 17", "panic: 27"} {
		var w DeferPanic
		w.Init()
		w.Resume(0, 0)
		w.Resume(0, exit)
		w.Resume(0, 0)
		if exit != 3 {
			if label, n := w.Offer(0); label != "delta" || n != 2 {
				t.Fatal(exit, label, n)
			}
			w.Resume(0, 1)
		}
		if label, n := w.Offer(0); label != "finish" || n != 1 {
			t.Fatal(exit, label, n)
		}
		w.Resume(0, 0)
		checkRecovery(t, w.Actors[0].Fault, want)
		if !w.Actors[0].Done() {
			t.Fatal(exit, w)
		}
	}
	for slot, want := range []string{"[-1]", "", "[1] with length 1", "[1073741824] with length 1"} {
		var w DeferredBounds
		w.Init()
		w.Resume(0, 0)
		w.Resume(0, slot)
		if label, n := w.Offer(0); label != "index" || n != 1 {
			t.Fatal(slot, label, n)
		}
		w.Resume(0, 0)
		if label, n := w.Offer(0); label != "delta" || n != 2 {
			t.Fatal(slot, label, n)
		}
		w.Resume(0, 1)
		if label, n := w.Offer(0); label != "finish" || n != 1 {
			t.Fatal(slot, label, n)
		}
		w.Resume(0, 0)
		checkRecovery(t, w.Actors[0].Fault, want)
		if !w.Actors[0].Done() {
			t.Fatal(slot, w)
		}
	}

	for choice := range 2 {
		var actor ExpectActor
		actor.Init()
		actor.Resume(0, 0)
		actor.Resume(0, choice)
		checkRecovery(t, actor.Actors[0].Fault, []string{"panic: missing panic", ""}[choice])
		var helper ExpectHelper
		helper.Init()
		helper.Resume(0, 0)
		helper.Resume(0, choice)
		helper.Resume(0, 0)
		checkRecovery(t, helper.Actors[0].Fault, []string{"", "panic: 17"}[choice])
		if label, n := helper.Offer(0); choice == 0 && (label != "resumed" || n != 1) || choice == 1 && n != 0 {
			t.Fatal(choice, label, n)
		}
		var expected ExpectAfterRecovery
		expected.Init()
		expected.Resume(0, 0)
		expected.Resume(0, choice)
		checkRecovery(t, expected.Actors[0].Fault, []string{"", "panic: 17"}[choice])
		var unexpected UnexpectedAfterRecovery
		unexpected.Init()
		unexpected.Resume(0, 0)
		unexpected.Resume(0, choice)
		checkRecovery(t, unexpected.Actors[0].Fault, []string{"panic: 13", ""}[choice])
	}
	var replace ReplaceRecovery
	replace.Init()
	replace.Resume(0, 0)
	checkRecovery(t, replace.Actors[0].Fault, "panic: 3")

	for key := range 2 {
		var read MissingRead
		var write MissingWrite
		read.Init()
		write.Init()
		for _, variant := range []int{0, key, 0} {
			read.Resume(0, variant)
			write.Resume(0, variant)
		}
		for _, fault := range []func() (string, string, bool){read.Actors[0].Fault, write.Actors[0].Fault} {
			msg, typ, assertion := fault()
			if key == 0 && msg != "" || key == 1 && (!strings.Contains(msg, "nil pointer dereference") || typ != "runtime.errorString" || assertion) {
				t.Fatal(key, msg, typ, assertion)
			}
		}
	}

	var direct NilPanic
	var converted ErrorNilPanic
	direct.Resume(0, 0)
	converted.Resume(0, 0)
	for _, fault := range []func() (string, string, bool){direct.Actors[0].Fault, converted.Actors[0].Fault} {
		message, typ, assert := fault()
		if assert || typ != "*runtime.PanicNilError" || !strings.HasSuffix(message, "panic called with nil argument") {
			t.Fatal(message, typ, assert)
		}
	}

	var a HelperArg
	a.Resume(0, 0)
	if msg, _, assertion := a.Actors[0].Fault(); !assertion || a.Actors[0].Limited() || msg == "" {
		t.Fatal(a)
	}
	var initial FramePairFault
	initial.Resume(0, 0)
	for variant := range 2 {
		s := initial
		s.Resume(0, variant)
		if label, n := s.Offer(0); label != "before fault" || n != 1 {
			t.Fatal(label, n)
		}
		s.Resume(0, 0)
		if msg, _, assertion := s.Actors[0].Fault(); assertion || s.Actors[0].Limited() || (msg != "") != (variant == 1) {
			t.Fatal(s)
		}
	}
}

func TestSpin(t *testing.T) {
	var initial spin
	initial.Resume(0, 0)
	for variant := range 2 {
		s := initial
		s.Resume(0, variant)
		if s.Actors[0].Limited() != (variant == 1) || hasFault(&s.Actors[0]) {
			t.Fatal(s)
		}
	}
}

func TestInstructionLimit(t *testing.T) {
	var initial limitEdge
	initial.Resume(0, 0)
	for variant := range 3 {
		s := initial
		s.Resume(0, variant)
		if strings.Contains(s.Actors[0].limit(), "no scheduling point") != (variant > 0) || s.Actors[0].Limited() != (variant > 0) || hasFault(&s.Actors[0]) {
			t.Fatal(variant, s)
		}
	}
}

func hasFault(s interface{ Fault() (string, string, bool) }) bool {
	msg, _, _ := s.Fault()
	return msg != ""
}

func TestSharedCounters(t *testing.T) {
	var initial PageHits
	initial.Init()
	tests := map[string]func(*PageHits) bool{}
	initial.Predicates(func(name string, cover bool, f func(*PageHits) bool) {
		if cover {
			t.Fatal(name)
		}
		tests[name] = f
	})
	if len(tests) != 5 || !tests["all recorded"](&initial) {
		t.Fatal("missing initial predicates")
	}
	serial, lost := initial, initial
	for i := range initial.Actors {
		for range 3 {
			serial.Resume(i, 0)
		}
		lost.Resume(i, 0)
	}
	for i := range initial.Actors {
		lost.Resume(i, 0)
		lost.Resume(i, 0)
	}
	if serial.Invariant() != "" || lost.Invariant() != "" || !tests["4"](&serial) || !tests["1"](&lost) || tests["all recorded"](&lost) || !tests["all recorded"](&initial) {
		t.Fatal(initial, serial, lost)
	}

	var r Restore
	r.Init()
	r.Resume(1, 0)
	if r.Invariant() != "" {
		t.Fatal("premature failure")
	}
	r.Resume(0, 0)
	if r.Invariant() == "" {
		t.Fatal("missed overwrite")
	}
}

func TestMutexExits(t *testing.T) {
	var r WrongRead
	var w WrongWrite
	for range 2 {
		r.Resume(0, 0)
		w.Resume(0, 0)
	}
	for _, fail := range []func() (string, string, bool){r.Actors[0].Fault, w.Actors[0].Fault} {
		if msg, typ, assertion := fail(); msg == "" || typ != "" || assertion {
			t.Fatal(r, w)
		}
	}
	var cycle Cycle
	for range 2 {
		for id := range cycle.Actors {
			cycle.Resume(id, 0)
		}
	}
	for id := range cycle.Actors {
		if label, n := cycle.Offer(id); label != "lock" || n != 0 || cycle.Actors[id].Done() {
			t.Fatal(id, cycle)
		}
	}
	var s Double
	s.Resume(0, 0)
	s.Resume(0, 0)
	if msg, typ, assertion := s.Actors[0].Fault(); msg == "" || typ != "" || assertion || !s.Actors[0].Done() {
		t.Fatal(s)
	}
}

func TestArithmeticFault(t *testing.T) {
	var initial division
	initial.Resume(0, 0)
	for v := range 2 {
		s := initial
		s.Resume(0, v)
		msg, typ, assertion := s.Actors[0].Fault()
		if assertion || (v == 0 && (msg == "" || typ != "runtime.errorString")) || (v == 1 && msg != "") {
			t.Fatal(v, s)
		}
	}
}

func TestLeafBudget(t *testing.T) {
	var s helperBudget
	s.Resume(0, 0)
	if !s.Actors[0].Limited() || hasFault(&s.Actors[0]) {
		t.Fatal(s)
	}
}

func TestBounds(t *testing.T) {
	var header HeaderBounds
	header.Init()
	header.Resume(0, 0)
	for variant, suffix := range []string{"[-1]", "", "[1] with length 1", "[1:0]"} {
		s := header
		s.Resume(0, variant)
		if suffix == "" {
			if !s.Actors[0].Done() || hasFault(&s.Actors[0]) {
				t.Fatal(variant, s)
			}
		} else if msg, typ, assertion := s.Actors[0].Fault(); typ != "runtime.boundsError" || assertion || !strings.HasSuffix(msg, suffix) {
			t.Fatal(variant, msg, typ)
		}
	}

	var view ViewBounds
	view.Resume(0, 0)
	for variant, suffix := range []string{"[::-1]", "[-1::]", "", "", "[::3] with capacity 2"} {
		s := view
		s.Resume(0, variant)
		if suffix == "" {
			if hasFault(&s.Actors[0]) || !s.Actors[0].Done() {
				t.Fatal(variant, s)
			}
		} else if msg, typ, assertion := s.Actors[0].Fault(); typ != "runtime.boundsError" || assertion || !strings.HasSuffix(msg, suffix) {
			t.Fatal(variant, msg, typ)
		}
	}

	var initial IndexCases
	initial.Resume(0, 0)
	for variant, suffix := range []string{"[-1]", "", "", "[2] with length 2", "[18446744073709551615] with length 2"} {
		s := initial
		s.Resume(0, variant)
		if suffix == "" {
			if label, n := s.Offer(0); label != "update" || n != 1 {
				t.Fatal(variant, s)
			}
			s.Resume(0, 0)
			if hasFault(&s.Actors[0]) || !s.Actors[0].Done() {
				t.Fatal(variant, s)
			}
		} else if msg, typ, assertion := s.Actors[0].Fault(); typ != "runtime.boundsError" || assertion || !strings.HasSuffix(msg, suffix) {
			t.Fatal(variant, msg, typ)
		}
	}
}

func TestClosedChannels(t *testing.T) {
	var send CloseFirst
	send.Resume(1, 0)
	send.Resume(0, 0)
	if label, n := send.Offer(1); label != "channel" || n != 1 {
		t.Fatal(label, n)
	}
	send.Resume(1, 0)
	if _, typ, assertion := send.Actors[1].Fault(); typ != "runtime.plainError" || assertion {
		t.Fatal(send)
	}
	var twiceDeferred DeferredTwice
	twiceDeferred.Resume(0, 0)
	if label, n := twiceDeferred.Offer(0); label != "close" || n != 1 {
		t.Fatal(label, n)
	}
	twiceDeferred.Resume(0, 0)
	if msg, typ, _ := twiceDeferred.Actors[0].Fault(); typ != "runtime.plainError" || !strings.HasSuffix(msg, "close of closed channel") {
		t.Fatal(twiceDeferred, msg)
	}
	var nilDeferred DeferredNil
	nilDeferred.Resume(0, 0)
	if msg, typ, _ := nilDeferred.Actors[0].Fault(); typ != "runtime.plainError" || !strings.HasSuffix(msg, "close of nil channel") {
		t.Fatal(nilDeferred, msg)
	}
	var pending DeferredPanic
	pending.Resume(0, 0)
	pending.Resume(0, 0)
	if label, n := pending.Offer(0); label != "close" || n != 1 {
		t.Fatal(label, n)
	}
	pending.Resume(0, 0)
	if msg, typ, _ := pending.Actors[0].Fault(); typ != "string" || !strings.HasSuffix(msg, "after send") || !pending.Channels.Ch0.Closed {
		t.Fatal(pending, msg)
	}
	var twice Twice
	twice.Resume(0, 0)
	twice.Resume(1, 0)
	if _, typ, assertion := twice.Actors[1].Fault(); typ != "runtime.plainError" || assertion {
		t.Fatal(twice)
	}
}

func TestWaitGroup(t *testing.T) {
	var blocked Blocked
	blocked.Init()
	blocked.Resume(0, 0)
	if label, n := blocked.Offer(0); label != "WaitGroup.Wait" || n != 0 || blocked.Actors[0].Done() {
		t.Fatal(blocked)
	}

	var duplicate Duplicate
	duplicate.Init()
	duplicate.Resume(0, 0)
	if msg, typ, assertion := duplicate.Actors[0].Fault(); typ != "string" || assertion || !strings.HasSuffix(msg, "sync: negative WaitGroup counter") {
		t.Fatal(duplicate, msg, typ)
	}
}

func TestPanicThroughStores(t *testing.T) {
	var p Panic
	p.Resume(0, 0)
	p.Resume(0, 2)
	for _, want := range []int64{0, 4} {
		if label, n := p.Offer(0); label != "atomic.StoreInt64" || n != 1 || p.Shared.X0 != want || hasFault(&p.Actors[0]) {
			t.Fatal(p, label, n)
		}
		p.Resume(0, 0)
	}
	if msg, typ, assertion := p.Actors[0].Fault(); typ != "int" || assertion || !strings.HasSuffix(msg, "panic: 2") || p.Shared.X0 != 2 {
		t.Fatal(p, msg, typ)
	}
}

func TestTextPanic(t *testing.T) {
	var s TextPanic
	s.Resume(0, 0)
	s.Resume(0, 0)
	for i, want := range []string{"hello", "世界"} {
		path := s
		path.Resume(0, i)
		path.Resume(0, 0)
		message, typ, assert := path.Actors[0].Fault()
		if typ != "string" || assert || !strings.HasSuffix(message, "panic: "+want) {
			t.Fatal(message, typ, assert)
		}
	}
}

func TestTreeBudget(t *testing.T) {
	var s TreeBudget
	s.Resume(0, 0)
	if !s.Actors[0].Limited() || hasFault(&s.Actors[0]) {
		t.Fatal(s)
	}
}

func TestWorkerSize(t *testing.T) {
	// Four values, a sum, and one word for all four program counters.
	if size := unsafe.Sizeof(Collect{}); size > 6*unsafe.Sizeof(int(0)) {
		t.Fatal(size)
	}
}

func TestSparseSnapshot(t *testing.T) {
	var histogram Latency
	if unsafe.Sizeof(histogram) > 128 {
		t.Fatalf("sparse histogram uses %d bytes", unsafe.Sizeof(histogram))
	}
}

func TestAssertions(t *testing.T) {
	var helper HelperValues
	helper.Resume(0, 0)
	helper.Resume(0, 0)
	if msg, _, assertion := helper.Actors[0].Fault(); !assertion || !strings.HasSuffix(msg, "n=3 prior=7 ready=true") {
		t.Fatal(msg)
	}
	var named NamedAssertion
	for range 3 {
		named.Resume(0, 0)
	}
	if msg, _, assertion := named.Actors[0].Fault(); !assertion || !strings.HasSuffix(msg, "scalars.code -1 -1 true") {
		t.Fatal(msg)
	}

	for n, want := range []string{"", "", "count 2 9223372036854775808 false", "prior=1 byte=int8 ready=true %"} {
		var s Assert
		s.Resume(0, 0)
		s.Resume(0, n)
		if n == 3 {
			s.Resume(0, 0)
		}
		msg, typ, assertion := s.Actors[0].Fault()
		if assertion != (n > 0) || typ != "" || !strings.HasSuffix(msg, want) {
			t.Fatal(n, msg, typ, assertion)
		}
	}
}

func TestDelay(t *testing.T) {
	run := func(s interface {
		Resume(int, int)
		Offer(int) (string, int)
	}, steps int) {
		for i := range steps {
			label, n := s.Offer(0)
			if n != 1 || i > 0 && label != "yield" {
				t.Fatalf("step %d: %s (%d)", i, label, n)
			}
			s.Resume(0, 0)
		}
		if label, n := s.Offer(0); n != 0 {
			t.Fatal(label, n)
		}
	}
	var plain RunDelay
	run(&plain, 4)
	var yield YieldDelay
	run(&yield, 3)
	if hasFault(&plain.Actors[0]) || hasFault(&yield.Actors[0]) {
		t.Fatal(plain, yield)
	}
	var reject RejectDelay
	run(&reject, 1)
	if msg, _, assertion := reject.Actors[0].Fault(); !assertion || !strings.Contains(msg, "unexpected call to modeltest.retryDelay") {
		t.Fatal(msg, assertion)
	}
}

// An identical bounds fault before registration must escape. A fault
// on the next loop iteration after registration must unwind normally.
func TestRecoveryLoop(t *testing.T) {
	for i := range 3 {
		var w RecoveryLoop
		w.Init()
		w.Resume(0, 0)
		w.Resume(0, i)
		for n := 0; !w.Actors[0].Done() && n < 4; n++ {
			w.Resume(0, 0)
		}
		if !w.Actors[0].Done() || w.Actors[0].Limited() || hasFault(&w.Actors[0]) != (i == 2) {
			t.Fatal(i, w.Actors[0])
		}
	}
}

func TestChoiceWidths(t *testing.T) {
	// Reset needs only a program counter and a three-way choice per actor.
	if size := unsafe.Sizeof(Reset{}.Actors[0]); size > 2 {
		t.Fatalf("Reset actor uses %d bytes", size)
	}
	if size := unsafe.Sizeof(Reset{}); runtime.GOARCH == "amd64" && size > 16 && size%16 != 0 {
		t.Fatalf("Reset snapshot needs a partial vector copy: %d bytes", size)
	}
	var s choiceWidths
	s.Resume(0, 0)
	for _, want := range []int{256, 257, 65536, 65537, 65537, 1} {
		if label, n := s.Offer(0); n != want {
			t.Fatalf("%s: got %d choices, want %d", label, n, want)
		}
		s.Resume(0, want-1)
	}
	checkRecovery(t, s.Actors[0].Fault, "all high")
}
