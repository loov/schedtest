package dispatch

import st "github.com/loov/schedtest"

// Positional rows may include callbacks before and after the setup.
// A nested setup in a callback belongs to the callback, not the row.
func positionalRows() {
	type scenario = st.Scenario
	type row struct {
		name   string
		before func()
		setup  func(*scenario)
		after  func(int)
	}
	_ = []row{
		{"other", func() {}, func(*scenario) {}, func(int) {}},
		{"target", func() { _ = func(*scenario) {} }, func(*scenario) {}, func(int) {}},
	}
}

func keyedRows() {
	type row struct {
		name  string
		setup func(*st.Scenario)
	}
	_ = []row{
		{name: "target", setup: func(*st.Scenario) {}},
		{name: "repeated", setup: func(*st.Scenario) {}},
		{setup: func(*st.Scenario) {}, name: "repeated"},
	}
}

func mapRows() {
	_ = map[string]func(*st.Scenario){
		"other":  func(*st.Scenario) {},
		"target": func(*st.Scenario) {},
	}
}
