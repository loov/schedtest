package protocol

import "testing"

func TestProgress(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		if s < 4 {
			n.Add("run", s+1, s != 3)
		}
		if s == 0 {
			n.Add("skip", 2, true)
		}
	}, Progress: []Response[int]{
		{"started", nil, func(s int) bool { return s == 1 || s == 2 }},
		{"returned", func(s int) bool { return s == 2 }, func(s int) bool { return s == 4 }},
	}}
	for step, next := range m.Successors(0) {
		if got, err := m.Replay([]Step{step}); err != nil || got != next {
			t.Fatal(step, next, got, err)
		}
	}
	r, err := m.Explore()
	if err == nil || r.Violation != "returned" {
		t.Fatal(r, err)
	}
	if s, e := m.Replay(r.Path); s != 3 || e != nil {
		t.Fatal(s, e)
	}
	m.Progress = m.Progress[:1]
	if r, err = m.Explore(); err != nil || r.States != 5 || r.Edges != 5 {
		t.Fatal(r, err)
	}
	m.Limit = 2
	if _, err = m.Explore(); err == nil {
		t.Fatal("accepted incomplete search")
	}
	m.Limit = 0
	m.Next = func(s int, n *Steps[int]) { n.Add("cycle", s, true) }
	if _, err = m.Explore(); err == nil {
		t.Fatal("accepted a cycle")
	}
}

func TestMergedSuffix(t *testing.T) {
	m := Model[int]{Next: func(s int, n *Steps[int]) {
		switch s {
		case 0:
			n.Add("short", 2, true)
			n.Add("trigger", 1, true)
		case 1:
			n.Add("merge", 2, true)
		case 2:
			n.Add("finish", 3, true)
		}
	}}
	for i := range 8 {
		m.Progress = append(m.Progress, Response[int]{"response", func(s int) bool { return s == 1 }, func(s int) bool { return i < 7 || s == 4 }})
	}
	for step, next := range m.Successors(0) {
		if got, err := m.Replay([]Step{step}); err != nil || got != next {
			t.Fatal(step, next, got, err)
		}
	}
	r, err := m.Explore()
	if err == nil || len(r.Path) != 3 || r.Path[0].Action != "trigger" {
		t.Fatal(r, err)
	}
	if _, err := m.Replay([]Step{{"stale", 0}}); err == nil {
		t.Fatal("stale replay accepted")
	}
	m.Terminal = func(s int) bool { return s == 4 }
	if r, _ := m.Explore(); r.Violation != "deadlock" {
		t.Fatal(r)
	}
}
