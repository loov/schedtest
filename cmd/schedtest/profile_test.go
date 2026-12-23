package main

import "testing"

func TestProfileCollision(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := checkRun("profile", ".", config{out: "./profile", cpu: "profile"}, nil); exitCode(err) != 2 {
		t.Fatal(err)
	}
}
