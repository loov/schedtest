package linear

import (
	"fmt"
	"go/token"
	"io"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
)

// WriteRegression writes a test that replays this case against a
// package-level Spec. Use the case and failure returned by Minimize.
//
// Config and Input must be built from Go's basic types, arrays and named
// structs declared at package level in pkg. Reflection cannot tell a type
// declared inside a function from a package-level one, so a local type
// passes this check but the generated test does not compile. It returns an
// error if the generated test would shadow spec or one of the types, for
// example a spec called c, t or opts.
func (c Case[Config, Input]) WriteRegression(w io.Writer, pkg, test, spec string, f *schedtest.Failure) error {
	g := generator{pkg: pkg}
	ctype, err := g.typ(reflect.TypeFor[Config]())
	if err != nil {
		return err
	}
	itype, err := g.typ(reflect.TypeFor[Input]())
	if err != nil {
		return err
	}
	if f == nil {
		return fmt.Errorf("linear: expected a failure")
	}
	opts, err := f.ReplayOptions()
	if err != nil {
		return err
	}
	var buf strings.Builder
	fmt.Fprintf(&buf, "opts:=%s\nc:=linear.Case[%s,%s]{Config:", opts, ctype, itype)
	if err := g.literal(&buf, reflect.ValueOf(c.Config)); err != nil {
		return err
	}
	fmt.Fprintf(&buf, ",Actors: []linear.Script[%s]{\n", itype)
	for _, script := range c.Actors {
		buf.WriteString("{")
		for _, choices := range script {
			buf.WriteString("{")
			for _, x := range choices {
				if err := g.literal(&buf, reflect.ValueOf(x)); err != nil {
					return err
				}
				buf.WriteString(",")
			}
			buf.WriteString("},")
		}
		buf.WriteString("},\n")
	}
	fmt.Fprintf(&buf, "}}\n%s.Check(t,c,opts)", spec)
	testFile := gosource.Regression{
		Package: pkg, Test: test, Target: spec,
		Import: "github.com/loov/schedtest/linear", Body: buf.String(), Names: g.names,
	}
	return testFile.WriteBody(w)
}

// generator checks that every named type comes from one package called
// pkg, other than this one, so the generated test can use bare names.
type generator struct {
	pkg, path string
	names     []string // package-level types in use
}

// typ returns the Go source for t as seen from inside pkg.
func (g *generator) typ(t reflect.Type) (string, error) {
	if t.PkgPath() == "" {
		switch t.Kind() {
		case reflect.Array:
			elem, err := g.typ(t.Elem())
			return fmt.Sprintf("[%d]%s", t.Len(), elem), err
		case reflect.Bool, reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
			reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
			if t.Name() != "" {
				return t.Name(), nil
			}
		}
		return "", fmt.Errorf("linear: unsupported regression type %s", t)
	}
	if !token.IsIdentifier(t.Name()) || !strings.HasPrefix(t.String(), g.pkg+".") {
		return "", fmt.Errorf("linear: use a builtin or package-level type from %s for %s", g.pkg, t)
	}
	if t.PkgPath() == reflect.TypeFor[Plan[int, int]]().PkgPath() {
		return "", fmt.Errorf("linear: cannot write a regression into package linear")
	}
	if g.path == "" {
		g.path = t.PkgPath()
	} else if g.path != t.PkgPath() {
		return "", fmt.Errorf("linear: types from %s and %s cannot share one regression", g.path, t.PkgPath())
	}
	g.names = append(g.names, t.Name())
	return t.Name(), nil
}

// literal writes constants in their typed context so String and GoString
// methods cannot change the generated regression.
func (g *generator) literal(b *strings.Builder, v reflect.Value) error {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fmt.Fprint(b, v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		fmt.Fprint(b, v.Uint())
	case reflect.Bool:
		b.WriteString(gosource.Bool(v.Bool()))
	case reflect.String:
		fmt.Fprintf(b, "%q", v.String())
	case reflect.Float32, reflect.Float64:
		s, err := float(v.Float(), v.Type().Bits())
		if err != nil {
			return err
		}
		b.WriteString(s)
	case reflect.Complex64, reflect.Complex128:
		x := v.Complex()
		re, err := float(real(x), v.Type().Bits()/2)
		if err != nil {
			return err
		}
		im, err := float(imag(x), v.Type().Bits()/2)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "complex(%s,%s)", re, im)
	case reflect.Array:
		t, err := g.typ(v.Type())
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%s{", t)
		for i := range v.Len() {
			if err := g.literal(b, v.Index(i)); err != nil {
				return err
			}
			b.WriteString(",")
		}
		b.WriteString("}")
	case reflect.Struct:
		t, err := g.typ(v.Type())
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%s{", t)
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if field.Name == "_" {
				continue
			}
			fmt.Fprintf(b, "%s:", field.Name)
			if err := g.literal(b, v.Field(i)); err != nil {
				return err
			}
			b.WriteString(",")
		}
		b.WriteString("}")
	default:
		return fmt.Errorf("linear: unsupported regression value %s", v.Kind())
	}
	return nil
}

// float formats a finite value so it converts back to the same bits.
func float(x float64, bits int) (string, error) {
	if math.IsInf(x, 0) || math.IsNaN(x) {
		return "", fmt.Errorf("linear: cannot write %v as a constant", x)
	}
	if x == 0 && math.Signbit(x) {
		return "", fmt.Errorf("linear: cannot write negative zero as a constant")
	}
	return strconv.FormatFloat(x, 'g', -1, bits), nil
}
