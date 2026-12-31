package dispatch

import "github.com/loov/schedtest"

// Positional rows may include callbacks before and after the setup.
// A nested setup in a callback belongs to the callback, not the row.
func positionalRows() {
	type scenario = schedtest.Scenario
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
		setup func(*schedtest.Scenario)
	}
	_ = []row{
		{name: "target", setup: func(*schedtest.Scenario) {}},
		{name: "repeated", setup: func(*schedtest.Scenario) {}},
		{setup: func(*schedtest.Scenario) {}, name: "repeated"},
	}
}

func mapRows() {
	_ = map[string]func(*schedtest.Scenario){
		"other":  func(*schedtest.Scenario) {},
		"target": func(*schedtest.Scenario) {},
	}
}
