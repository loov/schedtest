// Package statekey preserves distinctions that Go map lookup loses.
package statekey

import (
	"math"
	"reflect"
)

// NeedsCheck reports whether values of t can contain a signed zero,
// a NaN or an interface holding an incomparable value.
func NeedsCheck(t reflect.Type) bool {
	return UnequalField(t) != nil
}

// UnequalField returns the first float, complex or interface type in t.
func UnequalField(t reflect.Type) reflect.Type {
	switch t.Kind() {
	case reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.Interface:
		return t
	case reflect.Array:
		return UnequalField(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if bad := UnequalField(t.Field(i).Type); bad != nil {
				return bad
			}
		}
	}
	return nil
}

// Comparable reports whether x can be compared, including a nil interface.
func Comparable(x any) bool {
	return x == nil || reflect.ValueOf(x).Comparable()
}

// Valid reports whether x is safe to use as a state key. A NaN
// never matches itself, so a search could repeatedly visit that state.
func Valid[T comparable](x T) bool { return Comparable(x) && x == x }

// Signs distinguishes otherwise equal keys by the signs of their zeroes.
func Signs(x any) string { return SignsValue(reflect.ValueOf(x)) }

// SignsValue also accepts map keys and fields that cannot be interfaced.
func SignsValue(x reflect.Value) string {
	var signs []byte
	add := func(f float64) {
		if f == 0 {
			signs = append(signs, byte(math.Float64bits(f)>>63))
		}
	}
	var visit func(reflect.Value)
	visit = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Float32, reflect.Float64:
			add(v.Float())
		case reflect.Complex64, reflect.Complex128:
			c := v.Complex()
			add(real(c))
			add(imag(c))
		case reflect.Interface:
			visit(v.Elem())
		case reflect.Array:
			for i := range v.Len() {
				visit(v.Index(i))
			}
		case reflect.Struct:
			for i := range v.NumField() {
				visit(v.Field(i))
			}
		}
	}
	visit(x)
	return string(signs)
}
