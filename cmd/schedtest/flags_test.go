package main

import (
	"slices"
	"testing"
)

func TestBinaryBuildFlags(t *testing.T) {
	for _, args := range [][]string{{"-tags=real", "-test.tags=fake", "-test.modfile=bad"}, {"-tags=real", "-args", "-test.tags=fake", "-test.race", "-test.overlay=bad"}} {
		if flags := buildFlags(args); !slices.Equal(flags, []string{"-tags=real"}) {
			t.Error(args, flags)
		}
	}
}
