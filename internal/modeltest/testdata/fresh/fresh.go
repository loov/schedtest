// Package fresh exercises package initialization in a scenario.
package fresh

import "github.com/loov/schedtest"

type data [1<<20 + 1]byte

var (
	large  = data{7, 1 << 20: 29}
	Alias  = Values["a"]
	Values = map[string][]int{"a": {next()}}
	count  int
)

func next() int { count++; return count }

func init() { Alias[0] += next() }

func Setup(s *schedtest.Scenario) {
	s.Go("mutate", func(a *schedtest.Actor) {
		p := &large
		if p[0] != 7 || p[1] != 0 || p[len(p)-1] != 29 {
			panic("sparse array initializer")
		}
		n := a.Choose("delta", 2)
		if Values["a"][0] != 3 || next() != 3 {
			panic("wrong initial state")
		}
		p[len(p)-1] += byte(n)
		Alias[0] += n
		a.Step("keep")
		if Values["a"][0] != 3+n || p[len(p)-1] != 29+byte(n) {
			panic("lost alias")
		}
	})
}
