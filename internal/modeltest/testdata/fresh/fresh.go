// Package fresh exercises package initialization in a scenario.
package fresh

import "github.com/loov/schedtest"

var (
	Alias  = Values["a"]
	Values = map[string][]int{"a": {next()}}
	count  int
)

func next() int { count++; return count }

func init() { Alias[0] += next() }

func Setup(s *schedtest.Scenario) {
	s.Go("mutate", func(a *schedtest.Actor) {
		n := a.Choose("delta", 2)
		if Values["a"][0] != 3 || next() != 3 {
			panic("wrong initial state")
		}
		Alias[0] += n
		a.Step("keep")
		if Values["a"][0] != 3+n {
			panic("lost alias")
		}
	})
}
