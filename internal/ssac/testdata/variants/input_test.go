package variants

import (
	"bytes"
	"os"
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func TestLayout(t *testing.T) {
	src, err := os.ReadFile("input.go")
	if err != nil {
		t.Fatal(err)
	}
	var configs []st.ModelConfig
	for _, fields := range []string{"A, B [1]int", "B, A [1]int", "A, B [2]int", "A, B [1]int8", "A, B [1]int `json:\"value\"`"} {
		data := bytes.Replace(src, []byte("A, B [1]int"), []byte(fields), 1)
		data = bytes.Replace(data, []byte("x.A[0]"), []byte("int(x.A[0])+1"), 1)
		data = bytes.Replace(data, []byte("x.B[0]"), []byte("int(x.B[0])+1"), 1)
		if len(configs) > 0 {
			data = bytes.Replace(data, []byte("option[int]"), []byte("option[uint]"), 1)
		}
		configs = append(configs, st.ModelConfig{Overlay: map[string][]byte{"input.go": data}})
	}
	st.RunTestWithVariants(t, configs, func(t *testing.T) {
		var x pair
		x.A[0], x.B[0] = 2, 4
		for i, cfg := range configs {
			a, errA := st.CompileCaseWithConfig(cfg, x, row)
			b, errB := st.CompileCaseWithConfig(cfg, &x, address)
			c, errC := st.CompileCaseWithConfig(cfg, selected{Count: 3}, generic)
			if i == 0 {
				if errA != nil || errB != nil || errC != nil {
					t.Fatal(errA, errB, errC)
				}
				if got := c.Search(t, st.Options{}); got.Runs != 3 {
					t.Fatal(got)
				}
				if got := a.Search(t, st.Options{}); got.Runs != 3 {
					t.Fatal(got)
				}
				if got := b.Search(t, st.Options{}); got.Runs != 5 {
					t.Fatal(got)
				}
				continue
			}
			for _, err := range []error{errA, errB, errC} {
				if err == nil || !strings.Contains(err.Error(), "case input") {
					t.Fatalf("row %d: %v", i, err)
				}
			}
		}
	})
}
