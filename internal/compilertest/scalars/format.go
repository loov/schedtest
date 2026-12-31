package scalars

import (
	"fmt"

	"github.com/loov/schedtest"
)

type rank int

func FormatPause(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		n := a.Choose("value", 2)
		msg := fmt.Sprintf("%d %t %q", n, a.Step("pause"), "á🦦\x00")
		a.Step("later")
		if n == 0 {
			a.Fatal(msg)
		}
		a.Fatalf("got %s", fmt.Sprintf("%s %d", msg, rank(3)))
	})
}

func Width(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.Fatal(fmt.Sprintf("%*s", 1, "x")) })
}

func Precision(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.Fatal(fmt.Sprintf("%.2s", "x")) })
}

func Index(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.Fatal(fmt.Sprintf("%[1]d", 1)) })
}

func AliasFormat(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		formats := []string{"%d"}
		alias := formats
		alias[0] = "%x"
		a.Fatal(fmt.Sprintf(formats[0], 10))
	})
}

func AliasOperand(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		args := []any{1}
		alias := args
		alias[0] = 2
		a.Fatal(fmt.Sprintf("%d", args...))
	})
}

type customNumber int

func (customNumber) String() string { return "other" }

func Formatter(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.Fatal(fmt.Sprintf("%v", customNumber(3))) })
}

func FormatterPointer(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { var n int; a.Fatal(fmt.Sprintf("%v", &n)) })
}

func LocalFormat(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { type number int; a.Fatal(fmt.Sprintf("%d", number(3))) })
}

func LoopFormat(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		for range 2 {
			_ = fmt.Sprintf("%d", a.Index())
		}
	})
}

func RepeatedQuote(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		x := fmt.Sprintf("%q", "start")
		x = fmt.Sprintf("%q", x)
		x = fmt.Sprintf("%q", x)
		x = fmt.Sprintf("%q", x)
		x = fmt.Sprintf("%q", x)
		a.Fatal(x)
	})
}

func formatValue[T ~int](x T) string { return fmt.Sprintf("%d", x) }

func GenericFormat(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.Fatal(formatValue(rank(3))) })
}

func SideEffectFormat(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		f := func() string { a.Step("pause"); return "%d" }
		a.Fatal(fmt.Sprintf(f(), 1))
	})
}

type counter[T any] int

func GenericOperand(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.Fatal(fmt.Sprintf("%v", counter[int](3))) })
}
