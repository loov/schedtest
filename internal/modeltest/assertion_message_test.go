package modeltest

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/loov/schedtest"
)

type failCase struct {
	Format string
	Kind   int // how to fail
}

const (
	actorFatalf = iota
	actorFatal
	testFatalf
	testErrorf
	testFatal
	testError
	failKinds
)

// failWith fails through the assertion that kind selects. The formats are
// variables because vet rejects malformed constants.
func failWith(t *testing.T, a *schedtest.Actor, x failCase, args ...any) {
	switch x.Kind {
	case actorFatalf:
		a.Fatalf(x.Format, args...)
	case actorFatal:
		a.Fatal(args...)
	case testFatalf:
		t.Fatalf(x.Format, args...)
	case testErrorf:
		t.Errorf(x.Format, args...)
	case testFatal:
		t.Fatal(args...)
	case testError:
		t.Error(args...)
	}
}

// violation returns the text of a failed assertion and fails the test if
// the search stopped at a model limitation instead.
func violation(t *testing.T, x failCase, m schedtest.Compiled, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var limit schedtest.Limitation
	var broken schedtest.Violation
	if errors.As(err, &limit) || !errors.As(err, &broken) {
		t.Fatalf("%.40q, kind %d: want a violation, got %.300v", x.Format, x.Kind, err)
	}
	return err.Error()
}

// TestAssertionBadFormat checks that a mistake in the format of an assertion
// does not hide its failure, and that the message has Go's diagnostic.
func TestAssertionBadFormat(t *testing.T) {
	for _, format := range []string{
		"got %[3]d", "got %[0]d", "got %[x]d", "got %[1", "got %[-1]d", "got %[]d",
		"got %[1]2d", "got %[1].2d", "got %[2]*[1]d", "got %[9]*d %d", "got %.[7]*d %s",
		"got %[1]d %[5]d %d", "got %d %d %d", "got %", "got %!", "got %w", "got %T %p",
	} {
		for _, kind := range []int{actorFatalf, testFatalf, testErrorf} {
			x := failCase{format, kind}
			m, err := schedtest.CompileCase(x, func(s *schedtest.Scenario, x failCase) {
				s.Go("a", func(a *schedtest.Actor) { failWith(t, a, x, 2, "b") })
			})
			if got, want := violation(t, x, m, err), fmt.Sprintf(format, 2, "b"); !strings.Contains(got, want) {
				t.Errorf("want %q in %q", want, got)
			}
		}
	}
}

// TestAssertionTextLimit checks that a message too large to build still
// reports the failure.
func TestAssertionTextLimit(t *testing.T) {
	for _, tt := range []struct{ format, want string }{
		{strings.Repeat("%[1]*[2]d", 68), "%[1]*[2]d"},
		{strings.Repeat("%[1]*[2]d", 68) + "%[9]d", "%[9]d"},
	} {
		for _, kind := range []int{actorFatalf, testFatalf, testErrorf} {
			x := failCase{tt.format, kind}
			m, err := schedtest.CompileCase(x, func(s *schedtest.Scenario, x failCase) {
				s.Go("a", func(a *schedtest.Actor) { failWith(t, a, x, 1000000, 1) })
			})
			if got := violation(t, x, m, err); !strings.Contains(got, tt.want) {
				t.Errorf("want %q in %.300q", tt.want, got)
			}
		}
	}
	for kind := range failKinds {
		x := failCase{"%.3s %.3s %d", kind}
		m, err := schedtest.CompileCase(x, func(s *schedtest.Scenario, x failCase) {
			s.Go("a", func(a *schedtest.Actor) {
				half := strings.Repeat("x", 40<<20)
				failWith(t, a, x, half, half, 737373)
			})
		})
		if got := violation(t, x, m, err); !strings.Contains(got, "737373") {
			t.Error("the message lost the small operand")
		}
	}
}

// TestAssertionErrorCycle checks a joined error that contains itself, whose
// text the model cannot build.
func TestAssertionErrorCycle(t *testing.T) {
	for kind := range failKinds {
		x := failCase{"%v is %d", kind}
		m, err := schedtest.CompileCase(x, func(s *schedtest.Scenario, x failCase) {
			s.Go("a", func(a *schedtest.Actor) {
				err := errors.Join(errors.New("a"), errors.New("b"))
				err.(interface{ Unwrap() []error }).Unwrap()[1] = err
				failWith(t, a, x, err, 737373)
			})
		})
		if got := violation(t, x, m, err); !strings.Contains(got, "737373") {
			t.Errorf("lost an operand: %q", got)
		}
	}
}

// TestAssertionMessageRunes cuts a long message between two characters.
func TestAssertionMessageRunes(t *testing.T) {
	for shift := range 4 {
		m, err := schedtest.CompileCase(shift, func(s *schedtest.Scenario, shift int) {
			s.Go("a", func(a *schedtest.Actor) {
				a.Fatalf("%d"+strings.Repeat("x", shift)+strings.Repeat("\U0001F642", 9<<20), 7)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		v, ok := errors.AsType[schedtest.Violation](err)
		if !ok {
			t.Fatalf("want a violation, got %.300v", err)
		}
		if text := v.Error(); len(text) < 32<<20-4 || !utf8.ValidString(text) {
			t.Errorf("shift %d: %d bytes, valid UTF-8 %t", shift, len(text), utf8.ValidString(text))
		}
	}
}

type messageSize int
type messageAlias = messageSize

func (messageSize) String() string { panic("String in assertion") }

func TestAssertionTypeName(t *testing.T) {
	simple := func(s *schedtest.Scenario) {
		s.Go("a", func(a *schedtest.Actor) {
			a.Fatalf("%%T %T %d %T", messageSize(3), messageSize(4), messageAlias(5))
		})
	}
	indexed := func(s *schedtest.Scenario) {
		s.Go("a", func(a *schedtest.Actor) {
			a.Fatalf("%[1]*[2]T %[2]d %[2]T %T", 32, messageAlias(3), 7)
		})
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {MaxInstructions: 10000}} {
		for _, tc := range []struct {
			setup func(*schedtest.Scenario)
			want  string
		}{
			{simple, fmt.Sprintf("%%T %T %d %T", messageSize(3), messageSize(4), messageAlias(5))},
			{indexed, fmt.Sprintf("%[1]*[2]T %[2]d %[2]T %T", 32, messageAlias(3), 7)},
		} {
			m, err := cfg.Compile(tc.setup)
			if got := violation(t, failCase{}, m, err); !strings.Contains(got, tc.want) {
				t.Errorf("want %q in %q", tc.want, got)
			}
		}
	}
}

func TestAssertionTypeNameWithBadFormat(t *testing.T) {
	for _, format := range []string{
		"%T %[2]d", "%T %d", "%T %[0]T %[1]d", "%[7]d %T", "%T %d %[1]T",
		"%T %[x]d", "%T %[1", "%T %[]d", "%[1].2d %T", "%T %*d %[1]T",
		"%T %[1]*[3]d", "%T %.*d %[1]T", "%[1]T %λ %[1]T",
	} {
		for _, kind := range []int{actorFatalf, testFatalf, testErrorf} {
			x := failCase{format, kind}
			m, err := schedtest.CompileCase(x, func(s *schedtest.Scenario, x failCase) {
				s.Go("a", func(a *schedtest.Actor) { failWith(t, a, x, messageAlias(3)) })
			})
			if got, want := violation(t, x, m, err), fmt.Sprintf(format, messageAlias(3)); !strings.Contains(got, want) {
				t.Errorf("kind %d, format %q: want %q in %q", kind, format, want, got)
			}
		}
	}
}
