package modeltest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

type aliasEncoder[T any] struct{ value T }

var (
	encodedBase  any = &aliasEncoder[int]{}
	encodedAlias     = encodedBase
	aliasWrites  int
)

func (*aliasEncoder[T]) MarshalJSON() ([]byte, error) {
	aliasWrites++
	return []byte("1"), nil
}

func TestGlobalInterfaceAlias(t *testing.T) {
	encodeBox(encodedAlias)
	if aliasWrites == 0 {
		t.Fatal("missing callback")
	}
	_, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("read", func(*schedtest.Actor) { _ = aliasWrites })
	})
	if err == nil || !strings.Contains(err.Error(), "modeltest.aliasWrites") {
		t.Fatalf("want rejection of aliased writer, got %v", err)
	}
}
