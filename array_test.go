package schedtest

import (
	"math"
	"strings"
	"testing"
)

// TestTrackNaN checks that a type that can hold a value unequal to itself
// is rejected instead of adding a new dictionary entry on every scan.
func TestTrackNaN(t *testing.T) {
	nan := math.NaN()
	for name, track := range map[string]func(*Journal){
		"part":  func(j *Journal) { TrackPart(j, &nan) },
		"array": func(j *Journal) { TrackArray(j, []float64{1, nan}) },
		"field": func(j *Journal) { TrackPart(j, &struct{ X [1]any }{}) },
	} {
		func() {
			defer func() {
				if r, _ := recover().(string); !strings.Contains(r, "unequal to itself") {
					t.Errorf("%s: %q", name, r)
				}
			}()
			track(new(Journal))
		}()
	}
}
