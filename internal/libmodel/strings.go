// Copyright 2017 The Go Authors. All rights reserved.
// Portions adapted from Go's src/strings/builder.go. See LICENSE-Go.

package libmodel

import (
	"strings"
	"unicode/utf8"
)

// Builder runs in place of strings.Builder, whose methods reach the
// runtime. It keeps the same fields so that it shares the layout.
type Builder struct {
	addr *Builder
	buf  []byte
}

// copyCheck panics when b is a copy of a Builder that was written to, as
// in Go.
func (b *Builder) copyCheck() {
	if b.addr == nil {
		b.addr = b
	} else if b.addr != b {
		panic("strings: illegal use of non-zero Builder copied by value")
	}
}

func (b *Builder) String() string { return string(b.buf) }
func (b *Builder) Len() int       { return len(b.buf) }
func (b *Builder) Cap() int       { return cap(b.buf) }
func (b *Builder) Reset()         { b.addr, b.buf = nil, nil }

func (b *Builder) Grow(n int) {
	b.copyCheck()
	if n < 0 {
		panic("strings.Builder.Grow: negative count")
	}
	if cap(b.buf)-len(b.buf) < n {
		// Builder.grow allocates before copying, even when n overflows.
		buf := make([]byte, 2*cap(b.buf)+n)
		copy(buf, b.buf)
		b.buf = buf[:len(b.buf)]
	}
}

func (b *Builder) Write(p []byte) (int, error) {
	b.copyCheck()
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *Builder) WriteByte(c byte) error {
	b.copyCheck()
	b.buf = append(b.buf, c)
	return nil
}

func (b *Builder) WriteRune(r rune) (int, error) {
	b.copyCheck()
	n := len(b.buf)
	b.buf = utf8.AppendRune(b.buf, r)
	return len(b.buf) - n, nil
}

func (b *Builder) WriteString(s string) (int, error) {
	b.copyCheck()
	b.buf = append(b.buf, s...)
	return len(s), nil
}

// runeWidth reports the required length from the lead byte alone.
// An invalid lead already encodes a complete RuneError.
func runeWidth(b byte) int {
	switch {
	case b < 0xc2 || b > 0xf4:
		return 1
	case b < 0xe0:
		return 2
	case b < 0xf0:
		return 3
	default:
		return 4
	}
}

// Stop at the first invalid continuation. Later bytes can be uninitialized.
func runePrefix(p []byte) string {
	for i := 2; i < len(p); i++ {
		if prefix := string(p[:i]); utf8.FullRuneInString(prefix) {
			return prefix
		}
	}
	return string(p)
}

func DecodeRune(p []byte) (rune, int) {
	if len(p) == 0 {
		return utf8.RuneError, 0
	}
	n := runeWidth(p[0])
	if len(p) < n {
		return utf8.RuneError, 1
	}
	return utf8.DecodeRuneInString(runePrefix(p[:n]))
}

func FullRune(p []byte) bool {
	return len(p) != 0 && (len(p) >= runeWidth(p[0]) || utf8.FullRuneInString(runePrefix(p)))
}

// Keep reads of the slice in the model, including aliased writes.
func IndexByte(p []byte, c byte) int {
	for i, b := range p {
		if b == c {
			return i
		}
	}
	return -1
}

func IndexByteString(s string, c byte) int     { return strings.IndexByte(s, c) }
func LastIndexByteString(s string, c byte) int { return strings.LastIndexByte(s, c) }

// Callers in bytes and strings fill the entire slice before returning it.
func MakeNoZero(n int) []byte { return make([]byte, n) }
