package lanes

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestLanePartitions(t *testing.T) {
	fixturetest.LaneGraph(t, LateReader, fixturetest.Partition{States: 9, Steps: 15, Reduced: 9, Edges: 15, RejectedSwap: 0})
	fixturetest.LaneGraph(t, Two, fixturetest.Partition{States: 8, Steps: 12, Reduced: 5, Edges: 6, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Callback, fixturetest.Partition{States: 35, Steps: 60, Reduced: 20, Edges: 30, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Collect, fixturetest.Partition{States: 1124, Steps: 4000, Reduced: 125, Edges: 280, RejectedSwap: -1})
	fixturetest.LaneGraph(t, CallbackCollect, fixturetest.Partition{States: 1124, Steps: 4000, Reduced: 125, Edges: 280, RejectedSwap: -1})
	fixturetest.LaneGraph(t, LockedCollect, fixturetest.Partition{States: 1124, Steps: 4000, Reduced: 125, Edges: 280, RejectedSwap: -1})
	fixturetest.LaneGraph(t, PrivateLock, fixturetest.Partition{States: 15, Steps: 24, Reduced: 9, Edges: 12, RejectedSwap: -1})
	fixturetest.LaneGraph(t, NestedLocks, fixturetest.Partition{States: 23, Steps: 36, Reduced: 13, Edges: 18, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Records, fixturetest.Partition{States: 143, Steps: 264, Reduced: 77, Edges: 132, RejectedSwap: -1})
	fixturetest.LaneGraph(t, InitialFields, fixturetest.Partition{States: 8, Steps: 12, Reduced: 8, Edges: 12, RejectedSwap: -1})
	fixturetest.LaneGraph(t, InferredFields, fixturetest.Partition{States: 15, Steps: 24, Reduced: 9, Edges: 12, RejectedSwap: -1})
	fixturetest.LaneGraph(t, FieldGroup, fixturetest.Partition{States: 35, Steps: 60, Reduced: 20, Edges: 30, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Receive, fixturetest.Partition{States: 39, Steps: 80, Reduced: 23, Edges: 44, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Send, fixturetest.Partition{States: 124, Steps: 274, Reduced: 73, Edges: 145, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Rendezvous, fixturetest.Partition{States: 31, Steps: 56, Reduced: 17, Edges: 30, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Select, fixturetest.Partition{States: 79, Steps: 144, Reduced: 41, Edges: 75, RejectedSwap: -1})
	fixturetest.LaneGraph(t, CloseAfterSend, fixturetest.Partition{States: 35, Steps: 70, Reduced: 21, Edges: 39, RejectedSwap: -1})
	// Only the managed frame retains the literal at the next Step.
	fixturetest.LaneGraph(t, Compared, fixturetest.Partition{States: 48, Steps: 126, Reduced: 27, Edges: 63, RejectedSwap: -1, ManagedCounts: fixturetest.Counts{States: 80, Steps: 198, Reduced: 44, Edges: 99}})
	fixturetest.LaneGraph(t, ComparedLoop, fixturetest.Partition{States: 48, Steps: 98, Reduced: 27, Edges: 49, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Pairs, fixturetest.Partition{States: 143, Steps: 264, Reduced: 77, Edges: 132, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Shapes, fixturetest.Partition{States: 63, Steps: 144, Reduced: 35, Edges: 75, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Offset, fixturetest.Partition{States: 37, Steps: 53, Reduced: 22, Edges: 28, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Group, fixturetest.Partition{States: 26, Steps: 54, Reduced: 9, Edges: 12, RejectedSwap: -1})
	fixturetest.LaneGraph(t, IndirectIndex, fixturetest.Partition{States: 35, Steps: 60, Reduced: 20, Edges: 30, RejectedSwap: -1})
	fixturetest.LaneGraph(t, CopiedSlot, fixturetest.Partition{States: 35, Steps: 60, Reduced: 20, Edges: 30, RejectedSwap: -1})
	fixturetest.LaneGraph(t, PeerOffset, fixturetest.Partition{States: 47, Steps: 112, Reduced: 25, Edges: 57, RejectedSwap: -1, Runs: 66, Paths: 280})
	fixturetest.LaneGraph(t, PeerColumns, fixturetest.Partition{States: 24, Steps: 50, Reduced: 14, Edges: 25, RejectedSwap: -1})
	fixturetest.LaneGraph(t, PeerPointer, fixturetest.Partition{States: 24, Steps: 50, Reduced: 14, Edges: 25, RejectedSwap: -1})
	fixturetest.LaneGraph(t, Other, fixturetest.Partition{States: 3, Steps: 4, Reduced: 2, Edges: 2, RejectedSwap: -1})
	fixturetest.LaneGraph(t, PeerLoop, fixturetest.Partition{States: 15, Steps: 24, Reduced: 9, Edges: 12, RejectedSwap: -1})
	fixturetest.LaneGraph(t, PeerMixed, fixturetest.Partition{States: 61, Steps: 123, Reduced: 37, Edges: 73, RejectedSwap: -1})
	fixturetest.LaneGraph(t, PeerIncrement, fixturetest.Partition{States: 35, Steps: 60, Reduced: 20, Edges: 30, RejectedSwap: -1})
}

func TestLaneSchedules(t *testing.T) {
	fixturetest.LaneReplay(t, PeerWrite, fixturetest.Schedules{Passing: []string{"0,1,0,1"}, Schedules: []string{"0,0,0", "1,1.1,1"}})
	// Receive directly, collect a delivery, then have the sender choose
	// the second of two waiting workers.
	fixturetest.LaneReplay(t, HandoffPanic, fixturetest.Schedules{Schedules: []string{"2,1,1", "0,2,2,0", "0,1,2,2.1,1"}})
	fixturetest.LaneReplay(t, Observer, fixturetest.Schedules{Schedules: []string{"0,2", "1,0,2"}})
}

func TestLaneDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, MultipleClosers)
	fixturetest.RejectAtSource(t, SliceCapacity, SliceEnd, SliceOpen)
	fixturetest.RequireSnapshot(t, WrongColumn, Expose, ViaPointer, IndexBranch, SliceLeak, InferredCallback)
	fixturetest.RejectAtSource(t, Rebind, Pointer, Outside, Partial)
	fixturetest.RequireSnapshot(t, Check, Mutable, Escaping, Alias, Conditional, Reversed, Generic, Captured)
	fixturetest.RejectAtSource(t, FieldPointer, FieldClosure, PointerRecord, WholeRecord, CheckedRecord, LockEscape, DeferredLock, TryLock)
	fixturetest.RequireSnapshot(t, FieldHelper, FieldObserver, OtherField, Undeclared, WrongUnlock, Relock, Unbalanced, ConditionalLock)
	fixturetest.RejectAtSource(t, DifferentType)
	fixturetest.RequireSnapshot(t, Changed, ReusedLiteral)
	fixturetest.RejectAtSource(t, ChangedField, EscapingField, ClosedIndex, AfterCopy)
	fixturetest.RequireSnapshot(t, ChangedIndex, ExposedField, WrongElement, SideEffect, LoopIndex, BeforeIndex)
	fixturetest.RequireSnapshot(t, PeerLeakWrite, PeerAddress, PeerLeak, PeerFour)
}
