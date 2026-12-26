package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// flagsPrefix starts the line after the header that records the flags of
// schedgen. A file made with the defaults has no such line, and neither has
// one from a version that did not record them.
const flagsPrefix = "//schedgen:flags "

// flagsLine returns the line that records how to make out from in. The input
// is relative to the directory of out.
func (o Options) flagsLine(in, out string) string {
	var line strings.Builder
	add := func(name, value string) {
		if quoted := strconv.Quote(value); quoted != `"`+value+`"` || strings.Contains(value, " ") {
			value = quoted
		}
		line.WriteString(" -" + name + "=" + value)
	}
	if rel, err := relative(filepath.Dir(out), in); err != nil {
		add("in", filepath.ToSlash(in))
	} else if rel != "." {
		add("in", filepath.ToSlash(rel))
	}
	if !o.Tests {
		add("tests", "false")
	}
	for _, f := range []struct{ name, value string }{{"state", o.State}, {"omit", o.Omit}} {
		if list := names(f.value); len(list) > 0 {
			add(f.name, strings.Join(list, ","))
		}
	}
	if o.Native != "" {
		add("native", o.Native)
	}
	if line.Len() == 0 {
		return ""
	}
	return strings.TrimSpace(flagsPrefix) + line.String()
}

// relative returns path as seen from dir. Either can be relative to the
// working directory.
func relative(dir, path string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if path, err = filepath.Abs(path); err != nil {
		return "", err
	}
	return filepath.Rel(dir, path)
}

// Recorded returns the options and the input that schedgen made the file out
// with. It reports false if out does not record them.
func Recorded(out string) (o Options, in string, ok bool) {
	data, err := os.ReadFile(out)
	if err != nil {
		return o, "", false
	}
	return recorded(data, out)
}

// recorded is Recorded for the contents of out.
func recorded(data []byte, out string) (o Options, in string, ok bool) {
	o, in, ok = parseFlags(data)
	if in = filepath.FromSlash(in); !filepath.IsAbs(in) {
		in = filepath.Join(filepath.Dir(out), in)
	}
	return o, in, ok
}

// parseFlags reads the line that flagsLine writes.
func parseFlags(data []byte) (o Options, in string, ok bool) {
	if !generatedFile(data) {
		return o, "", false
	}
	_, data, _ = bytes.Cut(data, []byte("\n"))
	line, _, _ := bytes.Cut(data, []byte("\n"))
	text, found := strings.CutPrefix(strings.TrimSuffix(string(line), "\r"), flagsPrefix)
	if !found {
		return o, "", false
	}
	o.Tests, in = true, "."
	for text != "" {
		name, rest, found := strings.Cut(text, "=")
		if !found {
			return o, "", false
		}
		value, after, _ := strings.Cut(rest, " ")
		if quoted, err := strconv.QuotedPrefix(rest); err == nil {
			value, err = strconv.Unquote(quoted)
			if err != nil {
				return o, "", false
			}
			after = strings.TrimPrefix(rest[len(quoted):], " ")
		} else if strings.HasPrefix(rest, `"`) {
			return o, "", false
		}
		switch name {
		case "-in":
			in = value
		case "-tests":
			o.Tests = value == "true"
		case "-state":
			o.State = value
		case "-omit":
			o.Omit = value
		case "-native":
			o.Native = value
		default:
			return o, "", false
		}
		text = after
	}
	return o, in, true
}

// withoutFlags removes the line that flagsLine writes.
func withoutFlags(data []byte) []byte {
	if _, _, ok := parseFlags(data); !ok {
		return data
	}
	first, rest, _ := bytes.Cut(data, []byte("\n"))
	_, rest, _ = bytes.Cut(rest, []byte("\n"))
	return append(append(bytes.Clone(first), '\n'), rest...)
}
