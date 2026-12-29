package ssac

import (
	"fmt"

	"golang.org/x/tools/go/ssa"
)

// FrameHelper selects compiler fixtures that need both a normal layout
// and a second layout with one call forced into its own frame.
var FrameHelper func(setup *ssa.Function) (*ssa.Function, error)

// FixedCall checks the expansion itself. Merely requesting a frame would
// also succeed if the setup stopped calling the selected helper.
func FixedCall(setup *ssa.Function, cfg FixedConfig, helper *ssa.Function, frame bool) (Source, error) {
	if frame {
		cfg.Frame = helper
	}
	found, wrong := false, false
	cfg.ObserveCall = func(target *ssa.Function, framed bool) {
		if target == helper {
			found = true
			wrong = wrong || framed != frame
		}
	}
	src, err := Fixed(setup, cfg)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%s: no call to %s", setup, helper)
	}
	if wrong {
		return nil, fmt.Errorf("%s: expected a call to %s with frame=%t", setup, helper, frame)
	}
	return src, nil
}
