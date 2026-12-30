package scalars

import (
	"fmt"

	st "github.com/loov/schedtest"
)

type rank int

func FormatPause(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		n := a.Choose("value", 2)
		msg := fmt.Sprintf("%d %t %q", n, a.Step("pause"), "á🦦\x00")
		a.Step("later")
		if n == 0 {
			a.Fatal(msg)
		}
		a.Fatalf("got %s", fmt.Sprintf("%s %d", msg, rank(3)))
	})
}

func Width(s *st.Scenario) { s.Go("worker", func(a *st.Actor) { a.Fatal(fmt.Sprintf("%*s", 1, "x")) }) }

func Precision(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) { a.Fatal(fmt.Sprintf("%.2s", "x")) })
}

func Index(s *st.Scenario) { s.Go("worker", func(a *st.Actor) { a.Fatal(fmt.Sprintf("%[1]d", 1)) }) }

func AliasFormat(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		formats := []string{"%d"}
		alias := formats
		alias[0] = "%x"
		a.Fatal(fmt.Sprintf(formats[0], 10))
	})
}

func AliasOperand(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		args := []any{1}
		alias := args
		alias[0] = 2
		a.Fatal(fmt.Sprintf("%d", args...))
	})
}

type customNumber int

func (customNumber) String() string { return "other" }

func Formatter(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) { a.Fatal(fmt.Sprintf("%v", customNumber(3))) })
}

func FormatterPointer(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) { var n int; a.Fatal(fmt.Sprintf("%v", &n)) })
}

func LocalFormat(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) { type number int; a.Fatal(fmt.Sprintf("%d", number(3))) })
}

func LoopFormat(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		for range 2 {
			_ = fmt.Sprintf("%d", a.Index())
		}
	})
}

func RepeatedQuote(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		x := fmt.Sprintf("%q", "start")
		x = fmt.Sprintf("%q", x)
		x = fmt.Sprintf("%q", x)
		x = fmt.Sprintf("%q", x)
		x = fmt.Sprintf("%q", x)
		a.Fatal(x)
	})
}

func formatValue[T ~int](x T) string { return fmt.Sprintf("%d", x) }

func GenericFormat(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) { a.Fatal(formatValue(rank(3))) })
}

func SideEffectFormat(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		f := func() string { a.Step("pause"); return "%d" }
		a.Fatal(fmt.Sprintf(f(), 1))
	})
}

type counter[T any] int

func GenericOperand(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) { a.Fatal(fmt.Sprintf("%v", counter[int](3))) })
}
