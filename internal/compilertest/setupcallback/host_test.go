//go:build !schedtest_ssa

package setupcallback

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestMain(*testing.M) { fixturetest.Main() }
