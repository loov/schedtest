// Copyright 2018 The Go Authors. All rights reserved.
// Portions adapted from Go's src/errors/wrap.go. See LICENSE-Go.

package libmodel

import "strings"

// The model runs errors.Is, As and Unwrap itself until an error in
// the tree has its own Is, As or Unwrap method. It then runs these copies
// of the Go versions, which call those methods. errorChildren,
// assignError and sameError stand in for the parts the model keeps
// for its own error values.

// errorChildren reports whether err is an error value of the model,
// such as one from errors.New, fmt.Errorf or errors.Join, and returns the
// errors it wraps.
func errorChildren(err error) ([]error, bool) { return nil, false }

// asBuiltin searches the built-in error graph once, stopping if the
// rest of the search needs a method of the program.
func asBuiltin(err error, target any) (found, custom bool) { return false, false }

// assignError stores err in *target and reports whether the dynamic type
// of err fits the pointer's element type, as errors.As does.
func assignError(err error, target any) bool { return false }

// sameError reports whether err equals a comparable target or is a
// syscall.Errno that matches it.
func sameError(err, target error) bool { return false }

// JoinText renders a joined error when a child can have a replacement
// Error method. Each call may change later children through Unwrap.
func JoinText(err error) string {
	children, _ := errorChildren(err)
	text := make([]string, len(children))
	for i, child := range children {
		text[i] = child.Error()
	}
	return strings.Join(text, "\n")
}

// Is runs in place of errors.Is.
func Is(err, target error) bool {
	if err == nil || target == nil {
		return err == target
	}
	return is(err, target)
}

func is(err, target error) bool {
	for {
		if sameError(err, target) {
			return true
		}
		if children, builtin := errorChildren(err); builtin {
			for _, child := range children {
				if is(child, target) {
					return true
				}
			}
			return false
		}
		if x, ok := err.(interface{ Is(error) bool }); ok && x.Is(target) {
			return true
		}
		switch x := err.(type) {
		case interface{ Unwrap() error }:
			err = x.Unwrap()
			if err == nil {
				return false
			}
		case interface{ Unwrap() []error }:
			for _, err := range x.Unwrap() {
				if err != nil && is(err, target) {
					return true
				}
			}
			return false
		default:
			return false
		}
	}
}

// As runs in place of errors.As once the model has checked target.
func As(err error, target any) bool {
	direct, custom := as(err, target, target)
	return direct || custom
}

// As shares one destination. AsType lets hooks retain a pointer without
// exposing the result of a later direct match.
func as(err error, target, hook any) (direct, custom bool) {
	for err != nil {
		if assignError(err, target) {
			return true, false
		}
		if children, builtin := errorChildren(err); builtin {
			for _, child := range children {
				if direct, custom := as(child, target, hook); direct || custom {
					return direct, custom
				}
			}
			return false, false
		}
		if x, ok := err.(interface{ As(any) bool }); ok && x.As(hook) {
			return false, true
		}
		switch x := err.(type) {
		case interface{ Unwrap() error }:
			err = x.Unwrap()
		case interface{ Unwrap() []error }:
			for _, err := range x.Unwrap() {
				if direct, custom := as(err, target, hook); direct || custom {
					return direct, custom
				}
			}
			return false, false
		default:
			return false, false
		}
	}
	return false, false
}

// Unwrap runs in place of errors.Unwrap for an error with its own Unwrap
// method.
func Unwrap(err error) error {
	u, ok := err.(interface{ Unwrap() error })
	if !ok {
		return nil
	}
	return u.Unwrap()
}

// AsTypeOf carries the type argument of errors.AsType. Its one field
// takes the place of the err argument.
type AsTypeOf[E error] struct{ err error }

// AsType runs in place of errors.AsType.
func (a AsTypeOf[E]) AsType() (E, bool) {
	var result E
	if found, custom := asBuiltin(a.err, &result); !custom {
		return result, found
	}
	var hook E
	direct, custom := as(a.err, &result, &hook)
	if custom {
		return hook, true
	}
	return result, direct
}
