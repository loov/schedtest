// A regular executable has no test boundary. Refuse to run a scenario
// without compiled code, even when the program source is available.
package main

import (
	"log"
	"strings"

	"github.com/loov/schedtest"
)

var startup = 1

func main() {
	if value() != 2 || startup != 1 {
		log.Fatal("unexpected build or initializer")
	}
	_, err := schedtest.Compile(func(s *schedtest.Scenario) { s.Go("read", func(*schedtest.Actor) {}) })
	if err == nil || !strings.Contains(err.Error(), "RunTest") {
		log.Fatal("missing boundary error: ", err)
	}
}
