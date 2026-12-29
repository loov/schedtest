package proctree

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// zombies reports whether only dead processes that nobody has waited for
// are left in a group. A signal finds those too. When /proc does not tell,
// the answer is false.
func zombies(group int) bool {
	// A process can start another one and die while this reads the list,
	// which then lacks the new one. A second list has it.
	for range 2 {
		if !onlyZombies(group) {
			return false
		}
	}
	return true
}

func onlyZombies(group int) bool {
	paths, _ := filepath.Glob("/proc/[0-9]*/stat")
	found := false
	for _, path := range paths {
		stat, err := os.ReadFile(path) //nolint:forbidigo // not source
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			continue // it has ended
		}
		if err != nil {
			return false
		}
		member, dead := memberState(string(stat), group)
		if member && !dead {
			return false
		}
		found = found || member
	}
	return found
}

// memberState reads /proc/PID/stat. It treats a text that it cannot parse as
// a living member of the group. The state of a process is that of its first
// thread, which can end before the others.
func memberState(stat string, group int) (member, dead bool) {
	const state, pgrp, threads = 0, 2, 17 // after the name
	// The name is in parentheses and can contain more of them.
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(fields) <= threads {
		return true, false
	}
	member = fields[pgrp] == strconv.Itoa(group)
	n, err := strconv.Atoi(fields[threads])
	return member, member && fields[state] == "Z" && err == nil && n <= 1
}
