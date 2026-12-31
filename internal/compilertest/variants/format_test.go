package variants

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

// A typed snapshot formats named constants through aliases declared in
// the unedited package. A managed frame has the edited declaration.
func TestFormatVariant(t *testing.T) {
	tests := []struct{ operand, want string }{
		{"rank(3)", "3"},
		{"added(5)", "5"},
		{"narrow(1000)", "1000"},
		{"genericRank(11)", "11"},
		{"aliasRank(9)", "9"},
		{"stable(7)", "7"},
	}
	var configs []schedtest.ModelConfig
	for _, tc := range tests {
		src := `package variants
import ("fmt";"github.com/loov/schedtest")
type rank int
type added int
type narrow int
type stable int
type genericRank int
type aliasRank int
func printRank(s *schedtest.Scenario) {
 s.Go("print",func(a *schedtest.Actor){a.Fatal(fmt.Sprintf("result %v",` + tc.operand + `))})
}`
		configs = append(configs, schedtest.ModelConfig{Overlay: map[string][]byte{"format.go": []byte(src)}})
	}
	schedtest.RunWithVariants(t, configs, func(t *testing.T) {
		for i, tc := range tests {
			t.Run(tc.operand, func(t *testing.T) {
				cfg := configs[i]
				for _, limit := range []int{0, 10000} {
					cfg.MaxInstructions = limit
					m, err := cfg.Compile(printRank)
					if err != nil {
						t.Fatal(err)
					}
					_, err = m.Explore(schedtest.Options{})
					if err == nil || !strings.Contains(err.Error(), "result "+tc.want) {
						t.Fatalf("limit %d: %v", limit, err)
					}
				}
			})
		}
	})
}
