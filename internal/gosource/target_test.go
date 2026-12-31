package gosource

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestToolchainName(t *testing.T) {
	for version, want := range map[string]string{
		"go1.27.5":                   "go1.27.5",
		"go1.26.1 X:jsonv2":          "go1.26.1",
		"go1.27.5-X:nojsonv2":        "go1.27.5",
		"go1.27.5-custom-X:nojsonv2": "go1.27.5-custom",
	} {
		if got := toolchainName(version); got != want {
			t.Errorf("toolchainName(%q) = %q, want %q", version, got, want)
		}
	}
}

func TestBinaryToolchain(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "invalid")
	data, err := (Build{}).goCommand(t.TempDir(), "env", "GOVERSION")
	if err != nil || strings.TrimSpace(string(data)) != toolchainName(runtime.Version()) {
		t.Fatal(string(data), err)
	}
}

func TestBinaryExperiment(t *testing.T) {
	t.Setenv("GOEXPERIMENT", "invalid")
	data, err := (Build{}).goCommand(t.TempDir(), "env", "GOEXPERIMENT")
	if err != nil {
		t.Fatal(string(data), err)
	}
}

func TestConfiguredExperiment(t *testing.T) {
	if got := envFrom([]debug.BuildSetting{{Key: "GOEXPERIMENT", Value: "arenas"}}); len(got) != 1 || got[0] != "GOEXPERIMENT=arenas" {
		t.Fatal(got)
	}
}
