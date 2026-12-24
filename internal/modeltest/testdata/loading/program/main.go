// The program runs with -tags schedtestprobe. Outside go test as well, the
// interpreter must load the files the binary was built from.
package main

import (
	"log"
	"strings"

	"github.com/loov/schedtest"
)

// runs is set by main, so the model does not know its value.
var runs int

var startup = 1

func main() {
	runs = 1
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("write", func(*schedtest.Actor) { runs++ })
	})
	if err == nil || !strings.Contains(err.Error(), "unsupported mutable global loading/program.runs") {
		log.Fatal("want a rejection of runs, got ", err)
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
			if startup != 1 {
				panic("interpreter ran a test-only initializer")
			}
			if value() != 2 {
				panic("interpreter loaded the untagged file")
			}
		})
	})
	if err != nil {
		log.Fatal(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err != nil {
		log.Fatal(err)
	}
}
