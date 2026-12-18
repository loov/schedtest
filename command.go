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

// reportRun writes a separate failure file for each failing test so packages
// can run concurrently under the CLI.
func reportRun(t testing.TB, o Options, st Stats, err error) {
	dir := os.Getenv("SCHEDTEST_REPORT_DIR")
	if dir == "" {
		return
	}
	t.Helper()
	t.Logf("schedtest: %d states, %d paths, %d steps, complete %v", st.States, st.Runs, st.Steps, st.Complete)
	if o.PreemptionBound != nil {
		t.Logf("schedtest: preemption bound %d, complete within bound %v", *o.PreemptionBound, st.BoundComplete)
	}
	if o.Profile != nil {
		t.Logf("schedtest native: %+v", *o.Profile)
	}
	f, ok := errors.AsType[*Failure](err)
	if !ok || f.Reproducer() == nil {
		if err != nil {
			t.Log("schedtest: no replayable schedule for this failure")
		}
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
	defer func() {
		if e := file.Close(); e != nil {
			t.Error(e)
		}
	}()
	cause := failureSignature(f.Cause)
	if f.script != nil {
		cause = f.script.context + ": " + cause
	}
	if e = json.NewEncoder(file).Encode(command.Record{Package: cwd, Test: t.Name(), Schedule: Schedule(f.Reproducer()), Cause: cause}); e != nil {
		t.Error(e)
	}
}

// commandOptions applies the command's replay schedule unless the test
// chose one and enables native profiling for command reports.
func (o *Options) commandOptions(native bool) {
	if os.Getenv("SCHEDTEST_REPORT_DIR") == "" {
		return
	}
	if o.Schedule == "" {
		o.Schedule = *replayFlag
	}
	if native && o.Profile == nil {
		o.Profile = new(Profile)
	}
}

// minimizing reports whether the command requested a shorter reproducer.
func minimizing() bool {
	return os.Getenv("SCHEDTEST_REPORT_DIR") != "" && os.Getenv("SCHEDTEST_MINIMIZE") == "1"
}

// panicFailure keeps the panic message separate from the stack so retries can
// compare messages.
type panicFailure struct{ message, stack string }

// Error includes the stack captured in the panicking goroutine.
func (p *panicFailure) Error() string { return p.message + "\n" + p.stack }

// failureSignature identifies the error across replays without comparing
// goroutine numbers or stack addresses.
func failureSignature(err error) string {
	text := err.Error()
	if p, ok := errors.AsType[*panicFailure](err); ok {
		text = strings.TrimSuffix(text, "\n"+p.stack)
	}
	return fmt.Sprintf("%T %s", err, text)
}
