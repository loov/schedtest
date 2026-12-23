// Package statekey preserves distinctions that Go map lookup loses.
package statekey

import (
	"math"
	"reflect"
)

// NeedsCheck reports whether values of t can contain a signed zero,
// a NaN or an interface holding an incomparable value.
func NeedsCheck(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.Interface:
		return true
	case reflect.Array:
		return NeedsCheck(t.Elem())
	case reflect.Struct:
		for field := range t.Fields() {
			if NeedsCheck(field.Type) {
				return true
			}
		}
	}
	return false
}

// Signs distinguishes otherwise equal keys by the signs of their zeroes.
func Signs(x any) string {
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
	visit(reflect.ValueOf(x))
	return string(signs)
}
