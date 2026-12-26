package contract

import (
	"strings"
	"testing"
)

// Some libraries keep a writer, a handler or a function that one call
// installs, and use it in later calls of any function.
func TestInstalledCallbacks(t *testing.T) {
	const box = `package p
import("sync";"io";"os";"bufio";"log";"log/slog";"context";"testing";"foreign")
var _ io.Reader;var _ os.File;var _ bufio.Reader;var _ log.Logger;var _ slog.Level;var _ context.Context;var _ testing.T;var _=foreign.Count
type box struct{mu sync.Mutex;n int;l *log.Logger;w *bufio.Writer;r *bufio.Reader;s *bufio.Scanner}
type out struct{x *box}
func(o out) Write(p []byte)(int,error){x:=o.x;UNLOCK;return 0,nil}
func(o out) Read(p []byte)(int,error){x:=o.x;UNLOCK;return 0,nil}
type handler struct{slog.Handler;x *box}
func(h handler) Handle(context.Context,slog.Record)error{x:=h.x;UNLOCK;return nil}
var shared=&box{}
`
	for _, tt := range []struct{ install, use string }{
		{"func init(){log.SetOutput(out{shared})}", "log.Print(1)"},
		{"func setup(x *box){log.SetOutput(out{x})}", "log.Printf(\"\")"},
		{"func setup(x *box){set:=log.SetOutput;set(out{x})}", "print:=log.Print;print(1)"},
		{"func setup(w io.Writer){log.SetOutput(w)};func start(x *box){setup(out{x})}", "log.Print(1)"},
		{"func Setup(w io.Writer){log.SetOutput(w)}", "log.Print(1)"},
		{"func setup(x *box){log.Default().SetOutput(out{x})}", "log.Print(1)"},
		{"func setup(x *box){x.l.SetOutput(out{x})}", "x.l.Print(1)"},
		{"func setup(x *box){log.SetOutput(out{x})}", "slog.Info(\"\")"},
		{"func setup(x *box){slog.SetDefault(slog.New(handler{x:x}))}", "slog.Info(\"\")"},
		{"func setup(x *box){slog.SetDefault(slog.New(handler{x:x}))}", "slog.Default().Info(\"\")"},
		{"func setup(x *box){slog.SetDefault(slog.New(handler{x:x}))}", "log.Print(1)"},
		{"func setup(x *box){l:=slog.New(handler{x:x});slog.SetDefault(l)}", "defer slog.Warn(\"\")"},
		{"func setup(x *box){slog.SetDefault(slog.New(slog.NewTextHandler(out{x},nil)))}", "slog.Info(\"\")"},
		{"func setup(x *box){x.w.Reset(out{x})}", "x.w.Flush()"},
		{"func setup(x *box){x.r.Reset(out{x})}", "x.r.ReadByte()"},
		{"func setup(x *box){x.s.Split(func([]byte,bool)(int,[]byte,error){UNLOCK;return 0,nil,nil})}", "x.s.Scan()"},
	} {
		t.Run(tt.install+" "+tt.use, func(t *testing.T) {
			src := box + tt.install + "\n//schedtest:ensures x.n>0\nfunc(x *box) f(){x.n++;"
			checkGuardSource(t, strings.ReplaceAll(src+tt.use, "UNLOCK", "x.mu.Unlock()"), true)
			checkGuardSource(t, strings.ReplaceAll(src+tt.use, "UNLOCK", "_=x"), false)
			checkGuardSource(t, strings.ReplaceAll(src+"x.n=len(\"\")", "UNLOCK", "x.mu.Unlock()"), false)
		})
	}
}
