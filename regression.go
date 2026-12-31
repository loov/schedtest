package schedtest

import (
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/search"
)

// WriteScenario writes a Go test that replays f against a named setup in
// the same package. It declares cfg before running the compiled test.
// Script failures preserve the commands and predicate checks.
func (cfg ModelConfig) WriteScenario(w io.Writer, pkg, test, setup string, f *Failure) error {
	config, err := configSource(cfg, setup)
	if err != nil {
		return err
	}
	return search.WriteCompiledScenario(w, pkg, test, setup, config, f)
}

// configSource omits zero fields and protects booleans from shadowing.
func configSource(cfg ModelConfig, setup string) (string, error) {
	var b strings.Builder
	b.WriteString("schedtest.ModelConfig{")
	v := reflect.ValueOf(cfg)
	for i := range v.NumField() {
		field := v.Field(i)
		if field.IsZero() {
			continue
		}
		b.WriteString(v.Type().Field(i).Name + ":")
		// A composite literal includes its type. All map and slice
		// fields use string and Overlay also spells out uint8.
		switch {
		case field.Kind() == reflect.Bool:
			b.WriteString(gosource.Bool(field.Bool()))
		case setup == "string" && (field.Kind() == reflect.Map || field.Kind() == reflect.Slice),
			setup == "uint8" && field.Type() == reflect.TypeFor[map[string][]byte]():
			return "", fmt.Errorf("schedtest: setup %s hides a builtin type in ModelConfig.%s", setup, v.Type().Field(i).Name)
		default:
			fmt.Fprintf(&b, "%#v", field.Interface())
		}
		b.WriteByte(',')
	}
	b.WriteByte('}')
	return b.String(), nil
}
