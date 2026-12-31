package progress

import (
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func chooseSpeed[T ~int](a *st.Actor, n T) int {
	a.Step("write")
	return int(n) + a.ChooseNamed("write", []string{"fast", "slow"})
}

func names(s *st.Scenario) {
	var result int
	s.Go("write", func(a *st.Actor) {
		a.Step("write")
		options := []string{"slow", "fast"}
		n := a.ChooseNamed("write", options)
		result = chooseSpeed(a, n*2)
	})
	s.Predicate("both fast", func() bool { return result == 2 })
	s.Group("reader", 2, func(a *st.Actor) {
		for range 2 {
			a.ChooseNamed("write", []string{"", "slow", "slow"})
		}
	})
	s.Go("numeric", func(a *st.Actor) { a.Choose("write", 2) })
}

func TestNamedChoices(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		checkChoices(t)
		st.Check(t, names, st.Options{Schedule: "0,0,0.1,0,0,1,1.1,1.2,2,2,2,3,3.1"})
	})
}

func TestModelChoices(t *testing.T) { checkChoices(t) }

func checkChoices(t *testing.T) {
	t.Helper()
	rows, err := st.Compile(namedRows)
	if err != nil {
		t.Fatal(err)
	}
	var fill st.Script
	fill.Choose("fill", "row", "last")
	fill.Choose("fill", "bit", "one")
	fill.Expect("filled")
	if path, err := fill.Resolve(rows); err != nil || st.Schedule(path) != "0,0.1,0.1" {
		t.Fatal(path, err)
	}
	lanes, err := st.Compile(namedLanes)
	if err != nil {
		t.Fatal(err)
	}
	var work st.Script
	work.Choose("work[1]", "bit", "one")
	if path, err := work.Resolve(lanes); err != nil || st.Schedule(path) != "1,1.1" {
		t.Fatal(path, err)
	}
	m, err := st.Compile(names)
	if err != nil {
		t.Fatal(err)
	}
	var through, write, read st.Script
	through.Through("write", "write")
	if path, err := through.Resolve(m); err != nil || st.Schedule(path) != "0,0" {
		t.Fatal(path, err)
	}
	write.Choose("write", "write", "fast")
	if path, err := write.Resolve(m); err != nil || st.Schedule(path) != "0,0,0.1" {
		t.Fatal(path, err)
	}
	write.Choose("write", "write", "fast")
	write.Expect("both fast")
	if path := write.Check(t, m); st.Schedule(path) != "0,0,0.1,0,0" {
		t.Fatal(path)
	}
	for range 2 {
		read.Choose("reader[1]", "write", "")
	}
	if path, err := read.Resolve(m); err != nil || st.Schedule(path) != "2,2,2" {
		t.Fatal(path, err)
	}
	for _, tc := range []struct{ actor, name, want string }{
		{"reader[0]", "slow", "ambiguous choice"},
		{"reader[1]", "fast", "unknown choice"},
		{"numeric", "fast", "requires a choice"},
	} {
		var bad st.Script
		bad.Choose(tc.actor, "write", tc.name)
		if path, err := bad.Resolve(m); len(path) != 1 || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatal(tc, path, err)
		}
	}
	// Replaying a numeric prefix and starting at a saved PC must
	// select the second table even though the labels are identical.
	m.Initial = m.Resume(m.Initial, st.Choice{})
	m.Initial = m.Resume(m.Initial, st.Choice{})
	m.Initial = m.Resume(m.Initial, st.Choice{Variant: 1})
	var again st.Script
	again.Choose("write", "write", "fast")
	again.Expect("both fast")
	if path, err := again.Resolve(m); err != nil || st.Schedule(path) != "0,0" {
		t.Fatal(path, err)
	}
}

func mutableNames(s *st.Scenario) {
	s.Go("a", func(a *st.Actor) {
		v := []string{"first"}
		alias := v
		alias[0] = "last"
		a.ChooseNamed("pick", v)
	})
}

func computedNames(s *st.Scenario) {
	s.Go("a", func(a *st.Actor) {
		name := "first"
		if a.Step("pause") {
			name = "last"
		}
		a.ChooseNamed("pick", []string{name})
	})
}

func emptyNames(s *st.Scenario) {
	s.Go("a", func(a *st.Actor) { a.ChooseNamed("pick", []string{}) })
}

func partialNames(s *st.Scenario) {
	s.Go("a", func(a *st.Actor) {
		a.ChooseNamed("pick", []string{"first", "last"}[1:])
	})
}

func chooseDepth(a *st.Actor, depth int) int {
	if depth == 0 {
		return a.ChooseNamed("bit", []string{"zero", "one"})
	}
	return chooseDepth(a, depth-1)
}

func namedRows(s *st.Scenario) {
	var rows [2][2]int
	s.Go("fill", func(a *st.Actor) {
		i := a.ChooseNamed("row", []string{"first", "last"})
		rows[i][0] = chooseDepth(a, i)
	})
	s.Predicate("filled", func() bool { return rows[1][0] == 1 })
}

func namedLanes(s *st.Scenario) {
	values := make([]int, 2)
	s.Group("work", 2, func(a *st.Actor) {
		values[a.Index()] = a.ChooseNamed("bit", []string{"zero", "one"})
	})
	st.Lanes(s, 0, values)
}

// Both sites use the same label. Only the first has choice names,
// and the second must retain the count computed from the first.
func computed(s *st.Scenario) {
	s.Go("size", func(a *st.Actor) {
		width := a.ChooseNamed("pick", []string{"one", "two"}) + 1
		if a.Choose("pick", width) >= width {
			panic("bad width")
		}
	})
}
func TestComputedChoices(t *testing.T) {
	m, err := st.Compile(computed)
	if err != nil {
		t.Fatal(err)
	}
	var path st.Script
	path.Choose("size", "pick", "two")
	got, err := path.Resolve(m)
	if err != nil || st.Schedule(got) != "0,0.1" {
		t.Fatal(got, err)
	}
}

// Exercise both sides of each storage boundary and a runtime count.
func choiceWidths(s *st.Scenario) {
	s.Go("worker", func(a *st.Actor) {
		i := a.Choose("byte", 256)
		j := a.Choose("larger", 257)
		k := a.Choose("short", 65536)
		l := a.Choose("wide", 65537)
		m := a.Choose("dynamic", l+1)
		a.Step("pause")
		if i == 255 && j == 256 && k == 65535 && l == 65536 && m == 65536 {
			panic("all high")
		}
	})
}
