package schedtest

import "github.com/loov/schedtest/internal/search"

func twoWriters() search.Machine[[2]int] {
	return search.Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if s[i] < 2 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int { s[c.Actor]++; return s }}
}
