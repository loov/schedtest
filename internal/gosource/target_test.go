package gosource

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestBinaryToolchain(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "invalid")
	data, err := (Build{}).goCommand(t.TempDir(), "env", "GOVERSION")
	if err != nil || strings.TrimSpace(string(data)) != runtime.Version() {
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
