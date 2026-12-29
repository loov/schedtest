package modeltest

import (
	"os/exec"
	"slices"
	"testing"
)

// Temporary modules have unique cache keys and no connection to the
// workspace or test filters of the invoking process. A fixture may opt
// into its own workspace or flags.
func moduleEnv(cmd *exec.Cmd, settings ...string) []string {
	env := append(cmd.Environ(), "GOWORK=off", "SCHEDTEST_SSA_CACHE=off", "GOFLAGS=")
	return append(env, settings...)
}

func TestModuleEnv(t *testing.T) {
	t.Setenv("GOWORK", "/another/go.work")
	t.Setenv("SCHEDTEST_SSA_CACHE", "/persistent")
	t.Setenv("GOFLAGS", "-run=^$")
	cmd := exec.Command("go", "test")
	cmd.Env = moduleEnv(cmd)
	for _, setting := range []string{"GOWORK=off", "SCHEDTEST_SSA_CACHE=off", "GOFLAGS="} {
		if !slices.Contains(cmd.Environ(), setting) {
			t.Errorf("missing %s", setting)
		}
	}
	cmd.Env = moduleEnv(cmd, "GOWORK=/fixture/go.work")
	if !slices.Contains(cmd.Environ(), "GOWORK=/fixture/go.work") || slices.Contains(cmd.Environ(), "GOWORK=off") {
		t.Error("ignored explicit workspace")
	}
}
