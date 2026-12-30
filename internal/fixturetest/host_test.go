//go:build !schedtest_ssa

package fixturetest

import (
	"errors"
	"go/token"
	"go/types"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func TestRequireAllSnapshots(t *testing.T) {
	prog := ssa.NewProgram(token.NewFileSet(), 0)
	setup := prog.NewFunction("setup", new(types.Signature), "test")
	reason := errors.New("unsupported operation")
	snapshot := compiler.TestLayout{Snapshot: true}
	shared := compiler.TestLayout{Shared: true, Rejected: reason}
	for _, tc := range []struct {
		name    string
		layouts []compiler.TestLayout
		ok      bool
	}{
		{"empty", nil, false},
		{"shared only", []compiler.TestLayout{shared}, false},
		{"snapshot", []compiler.TestLayout{snapshot, shared}, true},
		{"skipped", []compiler.TestLayout{snapshot, {}}, false},
		{"rejected", []compiler.TestLayout{{Rejected: reason}, snapshot}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := new(host)
			RequireAllSnapshots()(h)
			for _, layout := range tc.layouts {
				h.Bind(setup, layout)
			}
			if _, err := h.Files(); (err == nil) != tc.ok {
				t.Fatalf("expected success %t, got %v", tc.ok, err)
			}
		})
	}
}
