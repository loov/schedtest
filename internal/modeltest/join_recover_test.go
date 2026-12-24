package modeltest

import (
	"errors"
	"fmt"
	"testing"

	"github.com/loov/schedtest"
)

func brokenJoin() error {
	j := errors.Join(errors.New("root"))
	j.(interface{ Unwrap() []error }).Unwrap()[0] = nil
	return errors.Join(j)
}

func TestRecoverBrokenJoin(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("panic", func(a *schedtest.Actor) {
			j := brokenJoin()
			panicProgram(a, nilText, func() { _ = j.Error() })
			defer func() {
				if recover() != j {
					panic("lost original panic")
				}
			}()
			panic(j)
		})
	})
}

func TestFormatBrokenJoin(t *testing.T) {
	for i := range 5 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("print", func(*schedtest.Actor) {
				j := brokenJoin()
				defer func() {
					if recover() != nil {
						panic("escaped fmt")
					}
				}()
				switch i {
				case 0:
					_ = fmt.Sprintf("%v", j)
				case 1:
					_ = fmt.Sprintln(j)
				case 2:
					_ = fmt.Sprint(j)
				case 3:
					_ = fmt.Errorf("%w", j)
				case 4:
					_ = fmt.Sprintf("%s %v", codeError{1}, j)
				}
			})
		})
		if err == nil {
			_, err = m.Explore(schedtest.Options{})
		}
		if !errors.As(err, new(schedtest.Limitation)) {
			t.Errorf("format %d: want limitation, got %v", i, err)
		}
	}
}

func TestRecoverOpaqueJoin(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		s.Go("panic", func(*schedtest.Actor) {
			cycle := errors.Join(errors.New("placeholder"))
			cycle.(interface{ Unwrap() []error }).Unwrap()[0] = cycle
			for _, j := range []error{errors.Join(&plainError{1}), cycle} {
				func() {
					defer func() {
						if recover() != j {
							panic("lost original panic")
						}
					}()
					panic(j)
				}()
			}
		})
	})
}
