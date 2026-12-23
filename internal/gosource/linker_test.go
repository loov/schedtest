package gosource

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// TestLinkerVars checks the spellings of -X that the go command accepts.
func TestLinkerVars(t *testing.T) {
	for ldflags, want := range map[string]string{
		"":                             "",
		"-pluginpath -X -X p.v=1":      "p.v",
		"-pluginpath --X --X=p.v=1":    "p.v",
		"-pluginpath -X":               "",
		"-pluginpath -X=p.v=1":         "",
		"-s -w":                        "",
		"-X=a.b/c.v=1":                 "a.b/c.v",
		"-X p.v=1":                     "p.v",
		"--X=p.v=1 --X p.w=2":          "p.v p.w",
		"  -s   -X  p.v=a=b -w":        "p.v",
		`-X 'p.v=1 2' "-X=p.w=3 4" -s`: "p.v p.w",
		"all=-X=p.v=1":                 "p.v",
		"./... = -X p.v=":              "p.v",
		`p='-X=p.v=1'`:                 "p.v",
	} {
		if got := strings.Join(LinkFlag(ldflags).Names, " "); got != want {
			t.Errorf("%q sets %q, want %q", ldflags, got, want)
		}
	}
}

func TestLinkMatch(t *testing.T) {
	for _, tt := range []struct {
		pattern, pkg string
		want         bool
	}{
		{"", "m/sub", true},
		{"all", "m/sub", true},
		{"m/sub", "m/sub", true},
		{"m", "m/sub", false},
		{"m/...", "m", true},
		{"m/...", "m/sub", true},
		{"m/...", "more/sub", false},
		{"m/.../cmd/...", "m/sub/cmd", true},
		{"m/...", "m/vendor/sub", false},
		{"m/vendor/...", "m/vendor/sub", true},
		{"m/...", "m/vendor", true},
		{"m.org/...", "mxorg/sub", false},
	} {
		if got := linkMatch(command.LinkFlag{Pattern: tt.pattern}, tt.pkg, ""); got != tt.want {
			t.Errorf("%s on %s: got %t", tt.pattern, tt.pkg, got)
		}
	}
}

func TestLinkValues(t *testing.T) {
	out, _ := exec.Command("go", "tool", "link", "-h").CombinedOutput()
	found := false
	for line := range strings.Lines(string(out)) {
		line, ok := strings.CutPrefix(line, "  -")
		if !ok {
			continue
		}
		line, _, _ = strings.Cut(line, "\t")
		name, _, value := strings.Cut(strings.TrimSpace(line), " ")
		if slices.Contains(linkValues, name) != value {
			t.Errorf("-%s takes value %t", name, value)
		}
		found = true
	}
	if !found {
		t.Fatalf("missing linker flags: %s", out)
	}
}
