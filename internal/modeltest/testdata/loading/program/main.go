// The program runs with -tags schedtestprobe. Outside go test as well, the
// interpreter must load the files the binary was built from.
package main

import (
	"log"

	"github.com/loov/schedtest"
)

func main() {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) {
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
