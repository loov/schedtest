package schedtest

import (
	"fmt"
	"reflect"
)

// brokenError stands in for an error whose own methods panic, such as a nil
// pointer in an error interface, or that wraps itself. The search inspects
// errors outside any recover, where the panic would end the test binary
// without a report.
type brokenError struct{ err error }

// sound returns err, or a stand-in if errors.Is or errors.As could not
// search it even for one of the errors it wraps. An Is or As method that
// panics only on foreign errors is fine, since find expects that.
func sound(err error) (safe error) {
	if err == nil {
		return nil
	}
	defer func() {
		if recover() != nil {
			safe = &brokenError{err}
		}
	}()
	walkError(err, true, func(e error) bool {
		if x, ok := e.(interface{ Is(error) bool }); ok {
			x.Is(e)
		}
		if x, ok := e.(interface{ As(any) bool }); ok {
			x.As(reflect.New(reflect.TypeOf(e)).Interface())
		}
		return false
	})
	_ = err.Error()
	return err
}

// walkError calls visit on err and the errors it wraps, in the order of
// errors.Is, until visit returns true. In strict mode a panic
// reaches sound. Other searches can still inspect the next sibling.
func walkError(err error, strict bool, visit func(error) bool) bool {
	// Keep a total bound for errors that manufacture new children. A
	// cycle in one branch must not spend that bound on behalf of siblings.
	budget := 1 << 16
	active := make(map[error]bool)
	unchecked := budget / 8
	var walk func(error) bool
	walk = func(err error) bool {
		if err == nil {
			return false
		}
		if !strict {
			defer func() { _ = recover() }()
		}
		if budget--; budget < 0 {
			panic("too many wrapped errors")
		}
		if visit(err) {
			return true
		}
		if v := reflect.ValueOf(err); v.Comparable() && v.Equal(v) {
			if active[err] {
				panic("error wraps itself")
			}
			active[err] = true
			defer delete(active, err)
		} else {
			// Slices and values containing NaN cannot serve as map keys
			// for cycle detection. Leave room to inspect comparable siblings.
			unchecked--
			if unchecked < 0 {
				panic("too many uncomparable errors")
			}
		}
		switch x := err.(type) {
		case interface{ Unwrap() error }:
			return walk(x.Unwrap())
		case interface{ Unwrap() []error }:
			for _, child := range x.Unwrap() {
				if budget <= 0 {
					panic("too many wrapped errors")
				}
				if walk(child) {
					return true
				}
			}
		}
		return false
	}
	return walk(err)
}

// find is errors.AsType for errors from the code under test. Their methods
// can panic, match everything or never end. It skips nil pointers and an As
// method that reports a match without setting the target. A zero value
// counts only if As also overwrites a non-zero target with it.
func find[T error](err error) (found T, ok bool) {
	if err == nil {
		return found, false
	}
	defer func() { _ = recover() }()
	var zero T
	walkError(err, false, func(e error) bool {
		if b, broken := e.(*brokenError); broken {
			found, ok = find[T](b.err)
			return ok
		}
		v, is := e.(T)
		if is {
			p := reflect.ValueOf(v)
			is = p.Kind() != reflect.Pointer || !p.IsNil()
		} else if x, has := e.(interface{ As(any) bool }); has {
			func() {
				defer func() { _ = recover() }()
				is = x.As(&v) && (any(v) != any(zero) || setsZero[T](x))
			}()
		}
		if is {
			found, ok = v, true
		}
		return ok
	})
	return found, ok
}

// setsZero reports whether x.As writes a zero T over a non-zero one. It
// knows the integer, string and one-field struct errors of this package,
// and reports false for other types.
func setsZero[T error](x interface{ As(any) bool }) bool {
	var v, zero T
	f := reflect.ValueOf(&v).Elem()
	if f.Kind() == reflect.Struct && f.NumField() > 0 {
		f = f.Field(0)
	}
	switch {
	case !f.CanSet():
		return false
	case f.CanInt():
		f.SetInt(1)
	case f.Kind() == reflect.String:
		f.SetString("unset")
	default:
		return false
	}
	return x.As(&v) && any(v) == any(zero)
}

// has reports whether find finds a T in err.
func has[T error](err error) bool { _, ok := find[T](err); return ok }

// wraps reports whether err is or wraps target itself. It has the same
// purpose as find, but asks no Is method.
func wraps(err, target error) (ok bool) {
	defer func() { _ = recover() }()
	return walkError(err, false, func(e error) bool {
		b, broken := e.(*brokenError)
		return e == target || broken && wraps(b.err, target)
	})
}

// Error formats the original error.
func (b *brokenError) Error() string { return valueText(b.err) }

// Is matches the original error and skips methods that panic.
func (b *brokenError) Is(target error) (ok bool) {
	defer func() { _ = recover() }()
	equatable := reflect.TypeOf(target).Comparable()
	return walkError(b.err, false, func(e error) bool {
		defer func() { _ = recover() }()
		x, has := e.(interface{ Is(error) bool })
		return equatable && e == target || has && x.Is(target)
	})
}

// As matches the original error and skips methods that panic.
func (b *brokenError) As(target any) (ok bool) {
	defer func() { _ = recover() }()
	v := reflect.ValueOf(target).Elem()
	return walkError(b.err, false, func(e error) bool {
		defer func() { _ = recover() }()
		if reflect.TypeOf(e).AssignableTo(v.Type()) {
			v.Set(reflect.ValueOf(e))
			return true
		}
		x, has := e.(interface{ As(any) bool })
		return has && x.As(target)
	})
}

// signatureType returns the type of err as the search received it.
func signatureType(err error) string {
	if b, ok := err.(*brokenError); ok {
		err = b.err
	}
	return fmt.Sprintf("%T", err)
}
