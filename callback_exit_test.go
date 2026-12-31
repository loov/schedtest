package schedtest

import "github.com/loov/schedtest/internal/search"

func chainMachine() search.Machine[int] {
	return search.Machine[int]{Actors: 1,
		Offer: func(s, _ int) (string, int) {
			if s < 6 {
				return "x", 1
			}
			return "", 0
		},
		Resume: func(s int, _ Choice) int { return s + 1 },
		Check: func(s int) error {
			if s == 5 {
				return Violation("bug")
			}
			return nil
		},
	}
}
