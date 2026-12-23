package protocol

import (
	"strings"
	"testing"
)

func TestResponseLimitFirst(t *testing.T) {
	m := Model[int]{Next: func(int, *Steps[int]) {}, Progress: make([]Response[int], 64)}
	if _, err := m.Explore(); err == nil || !strings.Contains(err.Error(), "at most 63") {
		t.Fatalf("got %v", err)
	}
	if _, err := Explore64(m, Options64[int]{}); err == nil || !strings.Contains(err.Error(), "at most 7") {
		t.Fatalf("got %v", err)
	}
}

func TestGoalNames(t *testing.T) {
	holds := func(int) bool { return true }
	goal := Goal[int]{Name: "same", Holds: holds}
	m := Model[int]{Next: func(int, *Steps[int]) {}, Progress: []Response[int]{{Name: goal.Name, Then: holds}}, Cover: []Goal[int]{goal}}
	if _, err := m.Explore(); err != nil {
		t.Fatal(err)
	}
	m.Cover = append(m.Cover, goal)
	if _, err := m.Explore(); err == nil || !strings.Contains(err.Error(), "duplicate coverage goal") {
		t.Fatalf("got %v", err)
	}
}
