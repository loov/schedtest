package schedtest

import (
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

func TestFixedLeafReplacement(t *testing.T) {
	const dir = "internal/ssac/testdata/leafdepth"
	pkg := loadTestPackage(t, dir)
	cfg := ModelConfig{Replace: map[string]string{"leafdepth.original": "selected"}}
	v := loadVariant(pkg, gosource.Package{}, nil, sourceVariant{config: cfg}, nil)
	for _, name := range []string{"shallow", "deep"} {
		for _, variant := range []*variantBuild{nil, v} {
			r := setupRequest{host: pkg.Func(name), variant: variant, specialize: true}
			layout, err := r.layout(frameShapes{})
			if err != nil || len(layout.fixed) == 0 {
				t.Errorf("%s replaced=%t: missing fixed specialization: %v", name, variant != nil, err)
			}
		}
	}
	runTestCommand(t, dir, "go", "test", "-count=1", ".")
}
