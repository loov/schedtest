package proctree

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestZombies checks that dead processes that nobody waits for, as in a
// container whose first process is not an init, do not use up
// cmd.WaitDelay, and that a live process next to them still gets it.
func TestZombies(t *testing.T) {
	if script := os.Getenv("PROCTREE_ZOMBIES"); script != "" {
		// This process inherits the orphans and leaves them alone.
		const setChildSubreaper = 36
		if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, setChildSubreaper, 1, 0); errno != 0 {
			t.Fatal(errno)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", script)
		cmd.WaitDelay = 20 * time.Second
		out := &canceler{cancel: cancel}
		cmd.Stdout = out
		if err := Run(cmd); err == nil {
			t.Error("the command was not stopped")
		}
		if d := time.Since(out.at); d > 10*time.Second {
			t.Errorf("returned %v after the cancel", d)
		}
		pid, _, _ := strings.Cut(out.String(), "\n")
		if stat, err := os.ReadFile("/proc/" + pid + "/stat"); err != nil || !strings.Contains(string(stat), ") Z ") {
			t.Errorf("the orphan is no zombie: %q, %v", stat, err)
		}
		if strings.Contains(script, "cleaned") && !strings.HasSuffix(out.String(), "cleaned\n") {
			t.Errorf("no cleanup: output %q", out)
		}
		return
	}
	if signal.Ignored(os.Interrupt) {
		t.Skip("the command inherits the ignored interrupt")
	}
	// The orphans inherit the ignored interrupt, so they outlive the leader.
	const wait = `while kill -0 "$leader" 2>/dev/null; do sleep 0.01; done`
	const loop = `trap 'exit 1' INT; echo $orphan; while :; do sleep 0.05; done`
	for name, script := range map[string]string{
		"only":          `leader=$$; trap "" INT; (` + wait + `) >/dev/null & orphan=$!; ` + loop,
		"next to a job": `leader=$$; trap "" INT; (` + wait + `) >/dev/null & orphan=$!; (` + wait + `; sleep 1; echo cleaned) & ` + loop,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(os.Args[0], "-test.run=^TestZombies$", "-test.timeout=30s")
			cmd.Env = append(os.Environ(), "PROCTREE_ZOMBIES="+script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}

// TestZombieThread checks that a process whose first thread has ended does
// not pass for dead while another thread runs.
func TestZombieThread(t *testing.T) {
	for _, tt := range []struct {
		stat         string
		group        int
		member, dead bool
	}{
		{"7 (a) S 1 5 5 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9", 5, true, false},
		{"7 (a) Z 1 5 5 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9", 5, true, true},
		{"7 (a) Z 1 5 5 0 -1 0 0 0 0 0 0 0 0 0 20 0 3 0 9", 5, true, false},
		{"7 (a) Z 1 5 5 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9", 6, false, false},
		{"7 (a) Z 1 6 (b) S 1 5 5 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 9", 5, true, false},
		{"7 (a) Z", 5, true, false},
	} {
		if member, dead := memberState(tt.stat, tt.group); member != tt.member || dead != tt.dead {
			t.Errorf("%q in group %d: got %v, %v", tt.stat, tt.group, member, dead)
		}
	}
}
