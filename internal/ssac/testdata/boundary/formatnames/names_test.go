package formatnames

import (
	sprintf "fmt"
	system "syscall"
	"testing"

	sched "github.com/loov/schedtest"
)

// Exercise a function, a scalar alias and the alias for the operand
// itself. The package also owns the first candidate for a fresh name.
type machineSSA int
type wordSSA int
type formatType0SSA int
type schedtest0_machineSSA int

type fmt int
type st int
type syscall int

func TestNames(t *testing.T) {
	sched.RunTest(t, func(t *testing.T) {
		m, err := sched.Compile(func(s *sched.Scenario) {
			s.Go("worker", func(a *sched.Actor) {
				names := sprintf.Sprintf("%T %T %T %T", formatType0SSA(1), wordSSA(2), machineSSA(3), schedtest0_machineSSA(4))
				a.Step("later")
				if names != "formatnames.formatType0SSA formatnames.wordSSA formatnames.machineSSA formatnames.schedtest0_machineSSA" {
					panic("wrong operand type")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(sched.Options{Verify: true}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}

		m, err = sched.Compile(func(s *sched.Scenario) {
			s.Go("worker", func(a *sched.Actor) {
				names := sprintf.Sprintf("%T %T %T %T", fmt(1), st(2), syscall(3), system.Errno(4))
				if names != "formatnames.fmt formatnames.st formatnames.syscall syscall.Errno" {
					panic("wrong import type")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(sched.Options{Verify: true}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	})
}

type worldSSA struct{ N int }
type inputTypeSSA struct{ N int }

func TestCaseNames(t *testing.T) {
	sched.RunTest(t, func(t *testing.T) {
		m, err := sched.CompileCase(&worldSSA{N: 3}, func(s *sched.Scenario, x *worldSSA) {
			s.Go("worker", func(a *sched.Actor) { a.Choose("pick", x.N) })
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(sched.Options{}); err != nil || got.Runs != 3 {
			t.Fatal(got, err)
		}

		m, err = sched.CompileCase(inputTypeSSA{N: 2}, func(s *sched.Scenario, x inputTypeSSA) {
			s.Go("worker", func(a *sched.Actor) { a.Choose("pick", x.N) })
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(sched.Options{}); err != nil || got.Runs != 2 {
			t.Fatal(got, err)
		}
	})
}
