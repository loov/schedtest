package formatnames

import (
	// Both import names compete with generated package declarations.
	schedtest_0_machineSSA "fmt"
	schedtest0_factorySSA "syscall"
	"testing"

	"github.com/loov/schedtest"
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
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			s.Go("worker", func(a *schedtest.Actor) {
				names := schedtest_0_machineSSA.Sprintf("%T %T %T %T", formatType0SSA(1), wordSSA(2), machineSSA(3), schedtest0_machineSSA(4))
				a.Step("later")
				if names != "formatnames.formatType0SSA formatnames.wordSSA formatnames.machineSSA formatnames.schedtest0_machineSSA" {
					panic("wrong operand type")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{Verify: true}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}

		m, err = schedtest.Compile(func(s *schedtest.Scenario) {
			s.Go("worker", func(a *schedtest.Actor) {
				names := schedtest_0_machineSSA.Sprintf("@st.@worldSSA\x00 %T %T %T %T", fmt(1), st(2), syscall(3), schedtest0_factorySSA.Errno(4))
				// Assemble the expected text independently so mangling
				// a literal @ or NUL in both operands still fails.
				want := schedtest_0_machineSSA.Sprintf("%cst.%cworldSSA%c formatnames.fmt formatnames.st formatnames.syscall syscall.Errno", 64, 64, 0)
				if names != want {
					panic("wrong import type")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{Verify: true}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	})
}

type worldSSA struct{ N int }
type inputTypeSSA struct{ N int }

func TestCaseNames(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.CompileCase(&worldSSA{N: 3}, func(s *schedtest.Scenario, x *worldSSA) {
			s.Go("worker", func(a *schedtest.Actor) { a.Choose("pick", x.N) })
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{}); err != nil || got.Runs != 3 {
			t.Fatal(got, err)
		}

		m, err = schedtest.CompileCase(inputTypeSSA{N: 2}, func(s *schedtest.Scenario, x inputTypeSSA) {
			s.Go("worker", func(a *schedtest.Actor) { a.Choose("pick", x.N) })
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{}); err != nil || got.Runs != 2 {
			t.Fatal(got, err)
		}
	})
}
