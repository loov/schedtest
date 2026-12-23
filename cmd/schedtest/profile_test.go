package main

import (
	"errors"
	"os"
	"testing"
)

func TestProfileCollision(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := checkRun("profile", ".", config{out: "./profile", cpu: "profile"}, nil); exitCode(err) != 2 {
		t.Fatal(err)
	}
}

func TestProfileFailure(t *testing.T) {
	module(t, "exit", map[string]string{
		"exit_test.go": `package exit
import ("os";"testing")
func TestAbrupt(t *testing.T){os.Exit(1)}
func TestFailure(t *testing.T){t.Fatal("failed")}`,
	})
	if err := run([]string{"profile", "-run=TestAbrupt", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if _, err := os.Stat("cpu.out"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published incomplete profile: %v", err)
	}
	if err := run([]string{"profile", "-run=TestFailure", "."}); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if info, err := os.Stat("cpu.out"); err != nil || info.Size() == 0 {
		t.Fatal(info, err)
	}
}
