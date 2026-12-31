package caseinput

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type baseInput struct {
	First int
}

type batchInput[T any] struct {
	baseInput
	Limit T
}

type count[T any] int16

type pair[T any] struct{ A, B T }
type pairs = [2]pair[int]

type table struct {
	Rows  pairs
	Limit int
}

func incrementCell[T ~int](p *T) { *p++ }

func repeatCell[T ~int](p *T) {
	for range 2 {
		*p++
	}
}

func (x *batchInput[T]) Invariant() bool { return x.First >= 0 }

func localRequest[T any](t *testing.T, cfg schedtest.ModelConfig, x T, setup func(*schedtest.Scenario, T), bad bool) {
	t.Helper()
	m, err := cfg.CompileCase(x, setup)
	if err != nil {
		t.Fatal(err)
	}
	stats, failure := m.Explore(schedtest.Options{})
	if !bad {
		if failure != nil || !stats.Complete {
			t.Fatal(stats, failure)
		}
		return
	}
	if _, ok := errors.AsType[schedtest.Violation](failure); !ok {
		t.Fatal(stats, failure)
	}
	r, err := m.ReplayNative(t, failure)
	if err != nil || !r.Reproduced {
		t.Fatal(r, err)
	}
}

func TestModelLocal(t *testing.T) {
	testLocal(t)
	testFrames(t)
}
func TestLocal(t *testing.T) { schedtest.Run(t, testLocal) }

func TestFrameCases(t *testing.T) { schedtest.Run(t, testFrames) }

func testFrames(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		frameCases(t, schedtest.ModelConfig{Mode: mode})
		frameCases(t, schedtest.ModelConfig{Mode: mode, SharedMemory: true})
	}
}

// Neither the nested local name nor the large row table fits the
// typed layout. The managed frame must still copy the whole input.
func frameCases(t *testing.T, cfg schedtest.ModelConfig) {
	type inputTypeSSA struct{ N int }
	type outer struct{ Child inputTypeSSA }
	localRequest(t, cfg, outer{Child: inputTypeSSA{N: 41}}, func(s *schedtest.Scenario, x outer) {
		s.Go("one", func(a *schedtest.Actor) {
			x.Child.N++
			a.Step("updated")
			if x.Child.N != 42 {
				panic("lost nested field")
			}
		})
	}, false)
	type many struct{ Rows [1025]pair[int] }
	localRequest(t, cfg, many{Rows: [1025]pair[int]{0: {A: 7}, 1024: {B: 19}}}, func(s *schedtest.Scenario, x many) {
		s.Go("one", func(a *schedtest.Actor) {
			x.Rows[0].A++
			a.Step("updated")
			if x.Rows[0].A != 8 || x.Rows[1024].B != 19 {
				panic("lost row")
			}
		})
	}, false)
}

func TestLocalRejections(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		type inputTypeSSA struct{ N int }
		_, err := schedtest.CompileCase(nil, func(s *schedtest.Scenario, x *inputTypeSSA) {
			s.Go("one", func(*schedtest.Actor) { x.N++ })
		})
		if err == nil || !strings.Contains(err.Error(), "nil case input") {
			t.Fatalf("missing nil diagnostic: %v", err)
		}
		m, err := schedtest.CompileCase(1, func(s *schedtest.Scenario, n int) {
			s.Go("one", func(*schedtest.Actor) { repeatCell(&n) })
			s.Invariant(func() bool { return n == 1 })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		if _, ok := errors.AsType[schedtest.Violation](failure); !ok {
			t.Fatal(failure)
		}
		if _, err := m.ReplayNative(t, failure); err == nil || !strings.Contains(err.Error(), "needs forward branches") {
			t.Fatalf("missing source diagnostic for helper loop: %v", err)
		}
	})
}

func testLocal(t *testing.T) {
	type input struct {
		value int `tag:"v"`
		limit int
	}
	type alias = input
	type key = struct{ Value int }
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		t.Run("selected", func(t *testing.T) {
			m, err := cfg.CompileCase(table{Rows: pairs{{1, 2}, {3, 4}}}, func(s *schedtest.Scenario, x table) {
				s.Go("select", func(a *schedtest.Actor) {
					i := a.Choose("row", 2)
					row := &x.Rows[i]
					cell := &row.A
					a.Step("pause")
					row.B++
					*cell += 2
					if row.A != 2*i+3 || x.Rows[0].B+x.Rows[1].B != 7 {
						a.Fatal("wrong field")
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			opts := schedtest.Options{}
			if got := m.Search(t, opts); got.Runs != 2 {
				t.Fatal(mode, got)
			}
		})
		for _, v := range []int{2, 3} {
			t.Run("rows", func(t *testing.T) {
				x := &table{Rows: pairs{{4, 5}, {6, 7}}, Limit: v + 10}
				localRequest(t, cfg, x, func(s *schedtest.Scenario, p *table) {
					alias := p
					s.Go("left", func(a *schedtest.Actor) {
						a.Step("pause")
						incrementCell(&alias.Rows[0].A)
					})
					s.Go("right", func(*schedtest.Actor) { p.Rows[1].B++ })
					s.Invariant(func() bool {
						return alias.Rows[0].B == 5 && p.Rows[1].A == 6 &&
							p.Rows[0].A+p.Rows[1].B <= p.Limit
					})
				}, v == 2)
				if x.Rows != (pairs{{4, 5}, {6, 7}}) {
					t.Fatal(x)
				}
			})
			t.Run("scalar", func(t *testing.T) {
				type mark = count[input]
				localRequest(t, cfg, mark(v), func(s *schedtest.Scenario, n mark) {
					s.Go("one", func(a *schedtest.Actor) {
						k := n
						a.Step("pause")
						if k != 2 {
							a.Fatal("unexpected mark")
						}
					})
				}, v == 3)
			})
			t.Run("indirect", func(t *testing.T) {
				type flag bool
				x := flag(v == 2)
				localRequest(t, cfg, &x, func(s *schedtest.Scenario, n *flag) {
					s.Go("one", func(a *schedtest.Actor) {
						a.Step("pause")
						if *n == false {
							a.Fatal("unset")
						}
					})
				}, v == 3)
			})
			t.Run("value", func(t *testing.T) {
				localRequest(t, cfg, alias{v, 3}, func(s *schedtest.Scenario, x alias) {
					s.Go("one", func(a *schedtest.Actor) {
						a.Step("pause")
						x.value++
					})
					s.Invariant(func() bool { return x.value <= x.limit })
				}, v == 3)
			})
			t.Run("pointer", func(t *testing.T) {
				x := &input{v, 3}
				localRequest(t, cfg, x, func(s *schedtest.Scenario, x *input) {
					alias := x
					s.Go("one", func(a *schedtest.Actor) {
						a.Step("pause")
						alias.value++
					})
					s.Invariant(func() bool { return x.value <= x.limit })
				}, v == 3)
				if x.value != v {
					t.Fatal(x)
				}
			})
			t.Run("nested", func(t *testing.T) {
				type packet struct {
					Data  struct{ X key }
					Limit int
				}
				p := packet{Limit: 3}
				p.Data.X.Value = v
				localRequest(t, cfg, p, func(s *schedtest.Scenario, x packet) {
					s.Go("one", func(a *schedtest.Actor) {
						a.Step("pause")
						x.Data.X.Value++
					})
					s.Invariant(func() bool { return x.Data.X.Value <= x.Limit })
				}, v == 3)
			})
			t.Run("generic", func(t *testing.T) {
				x := &batchInput[int]{baseInput{2}, v}
				localRequest(t, cfg, x, func(s *schedtest.Scenario, p *batchInput[int]) {
					s.Go("one", func(a *schedtest.Actor) {
						a.Step("pause")
						p.First -= p.Limit
					})
				}, v == 3)
			})
		}
	}
}
