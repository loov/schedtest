package compiler

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// TestBuildConstraint checks that the output carries the build constraint
// of the files it was generated from.
func TestBuildConstraint(t *testing.T) {
	const scenario = "package box\n//schedtest:scenario Fill Box.put*2\n"
	other := "package box\n//schedtest:scenario Again Box.put\n"
	host := "box_" + runtime.GOOS + "_test.go"
	for _, tt := range []struct {
		name       string
		files      map[string]string
		opts       Options
		want, fail string
	}{
		{name: "none", files: map[string]string{"box_test.go": scenario}},
		{name: "line", files: map[string]string{"box_test.go": "//go:build !integration\n\n" + scenario}, want: "//go:build !integration"},
		{name: "file name", files: map[string]string{host: scenario}, want: "//go:build " + runtime.GOOS},
		{name: "both", files: map[string]string{host: "//go:build !a || !b\n\n" + scenario}, want: "//go:build " + runtime.GOOS + " && (!a || !b)"},
		{name: "shared", files: map[string]string{"box_test.go": "//go:build !a\n\n" + scenario, "again_test.go": "//go:build !a\n\n" + other}, want: "//go:build !a"},
		{name: "mixed", files: map[string]string{"box_test.go": "//go:build !a\n\n" + scenario, "again_test.go": other}, fail: `again_test.go is built for "every build" and box_test.go for "!a"`},
		{name: "unrelated", files: map[string]string{"box_test.go": scenario, "more_test.go": "//go:build !a\n\npackage box\n"}},
		{name: "state", opts: Options{State: "num"}, files: map[string]string{"num.go": "//go:build !a\n\npackage box\ntype num struct{ N int }\n", "box_test.go": scenario}, want: "//go:build !a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.files["box.go"] = overlayBox
			overlayModule(t, tt.files)
			tt.opts.Tests = true
			err := tt.opts.Generate(".", DefaultOutput)
			if tt.fail != "" {
				if err == nil || !strings.Contains(err.Error(), tt.fail) {
					t.Fatalf("got %v, want %q", err, tt.fail)
				}
				if _, err := testOverlay(t); err != nil {
					t.Fatal("the overlay serves one build and needs no constraint:", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			code, err := os.ReadFile(DefaultOutput)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for line := range strings.Lines(string(code)) {
				if strings.HasPrefix(line, "//go:build") {
					got = strings.TrimSpace(line)
				}
			}
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestBuildFlags checks that Generate and Explain read the files that the
// flags of the build select.
func TestBuildFlags(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":      overlayBox,
		"box_test.go": "//go:build extra\n\npackage box\n//schedtest:scenario Fill Box.put*2\n",
	})
	opts := Options{Tests: true, Build: gosource.Build{Flags: []string{"-tags=extra"}}}
	if report, err := opts.Explain(".", ""); err != nil {
		t.Error("explain:", report, err)
	}
	if err := opts.Generate(".", DefaultOutput); err != nil {
		t.Error("generate:", err)
	}
}

// TestNameTags compares file names with the rules of go/build.
func TestNameTags(t *testing.T) {
	for name, want := range map[string][]string{
		"queue.go":                  nil,
		"linux.go":                  nil,
		"linux_test.go":             nil,
		"queue_test.go":             nil,
		"queue_unix.go":             nil,
		"queue_linux.go":            {"linux"},
		"queue_arm64_test.go":       {"arm64"},
		"queue_linux_arm64_test.go": {"linux", "arm64"},
		"linux_amd64.go":            {"amd64"},
		"queue_sched_test.go":       nil,
	} {
		if got := nameTags(name); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
