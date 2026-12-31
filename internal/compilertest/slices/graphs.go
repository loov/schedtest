package slices

import "github.com/loov/schedtest"

type node struct {
	value      int
	next, peer *node
}

// Recursive replaces a self-cycle while a writer can still hold the
// previous cycle. Following the saved link must update the original.
func Recursive(s *schedtest.Scenario) {
	var roots [2]*node
	var sum int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		n := a.Choose("slot", 2)
		p := new(node)
		p.value = n + 1
		p.next = p
		roots[n] = p
		a.Step("load")
		q := roots[n]
		a.Step("add")
		q.next.value += 3
		sum += roots[n].value
	})
	s.Invariant(func() bool { return sum <= 16 })
}

// Diamond publishes a cycle through a slice. Both parents share a
// child and only the suspended actor keeps the graph alive at "read".
func Diamond(s *schedtest.Scenario) {
	view := make([]*node, 1)
	var out int
	s.Go("owner", func(a *schedtest.Actor) {
		left, right, child := new(node), new(node), new(node)
		left.next, right.next = right, left
		left.peer, right.peer = child, child
		child.value = 7
		row := make([]*node, 1)
		row[0] = left
		view = row
		a.Step("load")
		p := view[0].next
		view[0] = nil
		a.Step("read")
		p.peer.value += 4
		out = p.next.peer.value
		a.Step("drop")
	})
	s.Invariant(func() bool { return out <= 11 })
}

type parent struct{ child *leaf[int] }
type leaf[T any] struct {
	value T
	up    *parent
}

// Mutual has no setup roots. A dead register must not retain an
// allocation at offset zero in field zero.
func Mutual(s *schedtest.Scenario) {
	s.Group("owner", 2, func(a *schedtest.Actor) {
		p := new(parent)
		q := new(leaf[int])
		p.child, q.up = q, p
		q.value = 7
		a.Step("keep")
		p.child.up.child.value++
		a.Step("drop")
	})
}

type unsupportedNode struct {
	next *unsupportedNode
	data map[int]int
}

func MapField(s *schedtest.Scenario) {
	var roots [1]*unsupportedNode
	s.Go("owner", func(*schedtest.Actor) { roots[0] = new(unsupportedNode) })
}

func EscapeField(s *schedtest.Scenario) {
	var roots [1]*int
	s.Go("owner", func(*schedtest.Actor) { p := new(node); roots[0] = &p.value })
}

func SaveField(s *schedtest.Scenario) {
	s.Go("owner", func(a *schedtest.Actor) {
		p := new(node)
		q := &p.value
		a.Step("write")
		*q++
	})
}

// Push can publish a stale head. The suspended writer's new node
// must retain its predecessor even after another writer replaces it.
func Push(s *schedtest.Scenario) {
	var head *node
	var sum int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		n := a.Choose("value", 2)
		p := &node{value: n + 1, next: head}
		a.Step("publish")
		head = p
		a.Step("add")
		head.value += 3
		sum += p.value
	})
	s.Invariant(func() bool { return sum <= 16 })
}

// Drop removes the last root of a cycle and reads the cleared cell
// after the next scheduling point.
func Drop(s *schedtest.Scenario) {
	var head *node
	var empty [1]bool
	s.Go("owner", func(a *schedtest.Actor) {
		p := new(node)
		p.next = p
		head = p
		a.Step("clear")
		head = nil
		a.Step("read")
		empty[0] = head == nil
	})
}

// A nil check on one root says nothing about a second root.
func WrongRoot(s *schedtest.Scenario) {
	var first, second *node
	s.Go("writer", func(a *schedtest.Actor) {
		first = new(node)
		a.Step("only first")
		second = first
	})
	s.Invariant(func() bool { return first == nil || second.value == 0 })
}
