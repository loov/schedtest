package modeltest

import (
	"math"
	"testing"

	"github.com/loov/schedtest"
)

func shiftMap[K comparable](m *map[K]uint, k K, n int) {
	(*m)[k] >>= n
}

func TestMapShiftAssignment(t *testing.T) {
	// Instrumented builds split a compound assignment into a read and a
	// write, so a failed shift can leave the entry absent.
	n := -1
	m := map[int]uint{}
	runtimeFailure(func() { m[0] <<= n })
	var none map[int]uint
	want := struct {
		Count int
		Nil   string
	}{len(m), runtimeFailure(func() { none[0] <<= n })}
	schedtest.CheckCase(t, want, func(s *schedtest.Scenario, want struct {
		Count int
		Nil   string
	}) {
		s.Go("shift", func(a *schedtest.Actor) {
			n := -1
			m := map[int]uint{}
			alias := m
			const negative = "runtime error: negative shift amount"
			for _, op := range []func(){
				func() { m[0] <<= n },
				func() { shiftMap(&alias, 1, n) },
			} {
				if got := runtimeFailure(op); got != negative || len(m) != want.Count {
					a.Fatal(got, len(m))
				}
				clear(m)
			}
			var none map[int]uint
			if got := runtimeFailure(func() { none[0] <<= n }); got != want.Nil {
				a.Fatal(got)
			}
			m[1] = 8
			if runtimeFailure(func() { m[1] <<= n }) != negative || m[1] != 8 {
				a.Fatal("lost existing entry")
			}
			if runtimeFailure(func() { m[0] = m[0] << n }) != negative || len(m) != 1 {
				a.Fatal("plain assignment inserted entry")
			}
			shiftMap(&m, 1, 2)
			if m[1] != 2 {
				a.Fatal("wrong shift")
			}
		})
	}, schedtest.Options{})
}

func decrementMap[K comparable](m *map[K]int, k K) { (*m)[k]-- }

func TestMapCompoundKey(t *testing.T) {
	var m map[any]int
	var bad any = []int{}
	inc := func() { m[bad]++ }
	want := [2]string{runtimeFailure(inc)}
	m = map[any]int{}
	want[1] = runtimeFailure(inc)
	schedtest.CheckCase(t, want, func(s *schedtest.Scenario, want [2]string) {
		s.Go("key", func(a *schedtest.Actor) {
			var m map[any]int
			var bad any = []int{}
			for _, text := range want {
				alias := m
				for _, op := range []func(){
					func() { m[[]int{}]++ },
					func() { decrementMap(&alias, bad) },
					func() { m[bad] += 3 },
				} {
					if got := runtimeFailure(op); got != text {
						a.Fatal(got, text)
					}
				}
				for _, op := range []func(){
					func() { m[bad] /= 2 },
					func() { m[bad] %= 2 },
					func() { m[bad] = m[bad] + 1 },
				} {
					if got := runtimeFailure(op); got != "hash of unhashable type: []int" {
						a.Fatal(got)
					}
				}
				m = map[any]int{}
			}
			m[1]++
			if m[1] != 1 || len(m) != 1 {
				a.Fatal("lost increment")
			}
		})
	}, schedtest.Options{})
}

func appendMap[K comparable](m *map[K][]int, k K) { (*m)[k] = append((*m)[k], 1) }

func appendConverted[K comparable](m map[K][]int, k K) { m[k] = append([]int(m[k]), 1) }

func TestMapAppendKey(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("append", func(a *schedtest.Actor) {
			m := map[any][]int{}
			type key = any
			var k key = []int{}
			keys := &struct{ list []any }{[]any{k}}
			const hash = "runtime runtime error: hash of unhashable type []int"
			for _, op := range []func(){
				func() { m[k] = append(m[k], 1) },
				func() { appendMap(&m, k) },
				func() { m[keys.list[0]] = append(m[keys.list[0]], 1) },
			} {
				panicProgram(a, hash, op)
			}
			const lookup = "runtime hash of unhashable type: []int"
			alias := m
			panicProgram(a, lookup, func() { alias[k] = append(m[k], 1) })
			panicProgram(a, lookup, func() { m[k] = append(m[opaque(k)], 1) })
			slice := []int{}
			panicProgram(a, lookup, func() { m[slice] = append(m[slice], 1) })
			panicProgram(a, "runtime runtime error: index out of range [0] with length 0", func() {
				m[k] = append(m[k], slice[0])
			})
			appendMap[any](&m, 1)
			if len(m) != 1 || m[1][0] != 1 {
				a.Fatal("lost append")
			}
			m = nil
			const nilMap = "runtime assignment to entry in nil map"
			panicProgram(a, nilMap, func() { m[k] = append(m[k], 1) })
			type values []int
			type aliasValues = []int
			panicProgram(a, nilMap, func() { m[k] = append(aliasValues(m[k]), 1) })
			panicProgram(a, nilMap, func() { m[k] = append([]int(values(m[k])), 1) })
			panicProgram(a, nilMap, func() { appendConverted(m, k) })
			// A conversion left around the result keeps the initial lookup.
			panicProgram(a, lookup, func() { m[k] = append(values(m[k]), 1) })
			panicProgram(a, lookup, func() { m[k] = []int(append(m[k], 1)) })
			var i uint8
			type list []any
			panicProgram(a, nilMap, func() { m[keys.list[int(i)]] = append(m[keys.list[int(i)]], 1) })
			panicProgram(a, nilMap, func() { m[list(keys.list)[0]] = append(m[keys.list[0]], 1) })
			// A conversion can still contain an ordinary call.
			panicProgram(a, lookup, func() { m[keys.list[int(opaque(i))]] = append(m[keys.list[int(opaque(i))]], 1) })
		})
	})
}

func appendMutate[K comparable, M ~map[K][]int](m M, key K) {
	m[key] = append(m[key], func() int {
		m[key] = []int{7}
		return 8
	}())
}

func TestMapAppendEffects(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("append", func(a *schedtest.Actor) {
			m := map[int][]int{}
			type alias = map[int][]int
			var other alias = m
			replace := func() int {
				other[0] = []int{7}
				return 8
			}
			m[0] = append(m[0], replace())
			if len(m[0]) != 2 || m[0][0] != 7 || m[0][1] != 8 {
				panic("stale entry")
			}
			type values []int
			m[0] = append([]int(values(m[0])), replace())
			if len(m[0]) != 2 || m[0][0] != 7 || m[0][1] != 8 {
				panic("stale converted entry")
			}
			appendMutate(m, 1)
			if len(m[1]) != 2 || m[1][0] != 7 {
				panic("generic append")
			}
			key := 1
			m[key] = append(m[key], func() []int {
				a.Step("replace")
				key = 2
				m[1] = []int{9}
				return []int{10}
			}()...)
			if len(m[1]) != 2 || m[1][0] != 9 || m[1][1] != 10 || m[2] != nil {
				panic("append after step")
			}
			m[0] = append(m[0], func() int {
				m = map[int][]int{0: {11}}
				return 12
			}())
			if len(m[0]) != 2 || m[0][0] != 11 || m[0][1] != 12 || len(other[0]) != 2 || other[0][1] != 8 {
				panic("replaced map")
			}
		})
	}
	schedtest.Both(t, setup)
	schedtest.ModelConfig{SharedMemory: true}.Check(t, setup, schedtest.Options{Verify: true})
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, setup, schedtest.Options{})
}

func TestMapAppendBranch(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		s.Go("branch", func(a *schedtest.Actor) {
			m := map[int][]bool{1: {true}}
			m[1] = append(m[1], a.Choose("skip", 2) == 1 || func() bool { delete(m, 1); a.Step("cleared"); return false }())
			if len(m[1]) == 1 && !m[1][0] {
				return
			}
			if len(m[1]) != 2 || !m[1][0] || !m[1][1] {
				panic("wrong branch")
			}
		})
	}
	schedtest.Both(t, setup)
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, setup, schedtest.Options{})
}

func TestMapAppendMake(t *testing.T) {
	// Go uses a temporary for make even when ordinary append would fuse it.
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("grow", func(a *schedtest.Actor) {
			n := math.MaxInt - a.Choose("delta", 1)
			m := map[int][]int{}
			panicProgram(a, "runtime runtime error: makeslice: len out of range", func() {
				m[0] = append(m[0], make([]int, n)...)
			})
		})
	})
}

type appendTable interface{ ~map[any][]int }
type namedAppendTable map[any][]int

func appendImplicit[M appendTable](m M, k []int) {
	m[k] = append(m[k], 1)
}

func appendBoxed[M ~map[any][]int](m M, k any) {
	m[k] = append(m[k], 1)
}

func TestMapAppendGenericInterfaceKey(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("append", func(a *schedtest.Actor) {
			type alias = []int
			var key alias
			const lookup = "runtime hash of unhashable type: []int"
			for _, m := range []namedAppendTable{nil, {}} {
				panicProgram(a, lookup, func() { appendImplicit(m, key) })
				panicProgram(a, lookup, func() { appendImplicit(map[any][]int(m), key) })
				want := "runtime runtime error: hash of unhashable type []int"
				if m == nil {
					want = "runtime assignment to entry in nil map"
				}
				panicProgram(a, want, func() { appendBoxed(m, key) })
				if m != nil {
					appendBoxed(m, 1)
					if len(m[1]) != 1 {
						a.Fatal("missing entry")
					}
				}
			}
		})
	})
}
