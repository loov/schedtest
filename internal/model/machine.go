package model

import (
	"reflect"
	"time"

	"github.com/loov/schedtest/internal/scheduler"
)

// Machine supplies transitions and observations to the public search API.
type Machine struct {
	Dynamic        bool
	Reference      func() Machine
	NativeStep     func(State, int) (string, bool)
	Operations     func(State, reflect.Value, *HistoryBuffer) int
	Symmetry       string
	Project        func(State) State
	Blocks         int
	Offer          func(State, int) (string, int)
	Initial        State
	Actors         int
	Resume         func(State, scheduler.Choice) State
	Check          func(State) error
	Terminal       func(State) error
	Delay          func(State) time.Duration
	ClockAccess    func(State) scheduler.Access
	Site           func(State, int) string
	StorageBytes   func() int64
	Changes        func(State, State) []scheduler.Change
	History        func([]scheduler.Event) []scheduler.WaitEdge
	Canonical      func(State) State
	Unstarted      func(State, int) bool
	Representative func(State, int) bool
	Access         func(State, int) scheduler.Access
	First, Count   int
	Walk           func() Machine
	StartTogether  func() bool
	StartConflict  func() bool
	Fork           func(State) Machine
	Leave          func(State)
	Storage        func() (int64, int64, int64)
	Seen           func(State) bool
}
