package linear

import (
	"fmt"
	"go/token"
	"io"
	"reflect"
	"strings"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/gosource"
)

// WriteRegression writes a test that replays this case against a
// package-level Spec. Use the case and failure returned by Minimize.
func (c Case[Config, Input]) WriteRegression(w io.Writer, pkg, test, spec string, f *schedtest.Failure) error {
	if f == nil {
		return fmt.Errorf("expected a failure")
	}
	ct, it := reflect.TypeFor[Config](), reflect.TypeFor[Input]()
	for _, t := range []reflect.Type{ct, it} {
		if !token.IsIdentifier(t.Name()) || t.PkgPath() != "" && !strings.HasPrefix(t.String(), pkg+".") {
			return fmt.Errorf("use a builtin or package-local type for %s", t)
		}
	}
	var buf strings.Builder
	fmt.Fprintf(&buf, "c:=linear.Case[%s,%s]{Config:", ct.Name(), it.Name())
	if err := literal(&buf, pkg, reflect.ValueOf(c.Config)); err != nil {
		return err
	}
	fmt.Fprintf(&buf, ",Actors: []linear.Script[%s]{\n", it.Name())
	for _, script := range c.Actors {
		buf.WriteString("{")
		for _, choices := range script {
			buf.WriteString("{")
			for _, x := range choices {
				if err := literal(&buf, pkg, reflect.ValueOf(x)); err != nil {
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
		Import: "github.com/loov/schedtest/linear", Body: buf.String(),
	}
	path := f.Reproducer()
	return testFile.Write(w, schedtest.Schedule(path), len(path))
}

// Emit constants in their typed context. A String or GoString method
// on an operation must not affect its representation in a regression.
func literal(b *strings.Builder, pkg string, v reflect.Value) error {
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fmt.Fprint(b, v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		fmt.Fprint(b, v.Uint())
	case reflect.Bool:
		fmt.Fprint(b, v.Bool())
	case reflect.String:
		fmt.Fprintf(b, "%q", v.String())
	case reflect.Struct:
		if !token.IsIdentifier(v.Type().Name()) || !strings.HasPrefix(v.Type().String(), pkg+".") {
			return fmt.Errorf("expected a named struct")
		}
		fmt.Fprintf(b, "%s{", v.Type().Name())
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if field.Name == "_" {
				continue
			}
			fmt.Fprintf(b, "%s:", field.Name)
			if err := literal(b, pkg, v.Field(i)); err != nil {
				return err
			}
			b.WriteString(",")
		}
		b.WriteString("}")
	default:
		return fmt.Errorf("unsupported regression value %s", v.Kind())
	}
	return nil
}
