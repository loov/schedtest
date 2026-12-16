package schedtest

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// Only the CLI supplies a report directory. Each test process gets
// independent files so go test can run several packages concurrently.
func reportRun(t testing.TB, o Options, st Stats, err error) {
	dir := os.Getenv("SCHEDTEST_REPORT_DIR")
	if dir == "" {
		return
	}
	t.Helper()
	t.Logf("schedtest: %d states, %d paths, %d steps, complete %v", st.States, st.Runs, st.Steps, st.Complete)
	if o.Profile != nil {
		t.Logf("schedtest native: %+v", *o.Profile)
	}
	f, ok := err.(*Failure)
	if !ok || len(f.reproducer()) == 0 {
		return
	}
	cwd, e := os.Getwd()
	if e != nil {
		t.Error(e)
		return
	}
	file, e := os.CreateTemp(dir, "failure-*.json")
	if e != nil {
		t.Error(e)
		return
	}
	defer file.Close()
	if e = json.NewEncoder(file).Encode(command.Record{Package: cwd, Test: t.Name(), Schedule: Schedule(f.reproducer()), Cause: failureSignature(f.Cause)}); e != nil {
		t.Error(e)
	}
}

func (o *Options) commandOptions(native bool) {
	if os.Getenv("SCHEDTEST_REPORT_DIR") == "" {
		return
	}
	if *replayFlag != "" {
		o.Schedule = *replayFlag
	}
	if native && o.Profile == nil {
		o.Profile = new(Profile)
	}
}

func minimizing() bool {
	return os.Getenv("SCHEDTEST_REPORT_DIR") != "" && os.Getenv("SCHEDTEST_MINIMIZE") == "1"
}

type panicFailure struct{ message, stack string }

func (p *panicFailure) Error() string { return p.message + "\n" + p.stack }

// Keep the actor and payload, but exclude changing goroutine numbers
// and stack addresses when matching across processes or engines.
func failureSignature(err error) string {
	text := err.Error()
	if p, ok := errors.AsType[*panicFailure](err); ok {
		text = strings.TrimSuffix(text, "\n"+p.stack)
	}
	return fmt.Sprintf("%T %s", err, text)
}
