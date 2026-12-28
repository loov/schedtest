package command

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordBytes(t *testing.T) {
	dir := t.TempDir()
	r := Record{Version: version, Scheduling: Model, Package: "pkg", Test: "Test", Schedule: "0", Cause: "panic: \xff", OldCause: "panic: \xfe"}
	if err := r.Report(dir); err != nil {
		t.Fatal(err)
	}
	if got, err := Reported(dir); err != nil || len(got) != 1 || got[0] != r {
		t.Errorf("%+v %v", got, err)
	}
	path := filepath.Join(dir, "saved.json")
	if err := r.Save(path); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(path); err == nil || !strings.Contains(err.Error(), "CauseBytes") {
		t.Errorf("missing failure record on duplicate save: %v", err)
	}
	if got, err := Load(path); err != nil || got != r {
		t.Errorf("%+v %v", got, err)
	}
}

func TestRecordScheduling(t *testing.T) {
	kinds := []Scheduling{Machine, Native, Model, SharedMemory}
	for _, saved := range kinds {
		r := Record{Version: version, Scheduling: saved, Schedule: "[]"}
		path := filepath.Join(t.TempDir(), "failure.json")
		if err := r.Save(path); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || got != r {
			t.Fatal(got, err)
		}
		for _, current := range kinds {
			if err := got.CheckScheduling(current); (err == nil) != (saved == current) {
				t.Errorf("saved %s, current %s: %v", saved, current, err)
			}
		}
	}
	for _, v := range []int{0, 1} {
		r := Record{Version: v}
		for _, current := range kinds {
			if err := r.CheckScheduling(current); (err == nil) != (current == Machine || current == Native) {
				t.Errorf("version %d, current %s: %v", v, current, err)
			}
		}
	}
	for _, bad := range []Record{{Version: version}, {Version: version, Scheduling: "future"}, {Version: version + 1, Scheduling: Model}, {Version: -1}} {
		path := filepath.Join(t.TempDir(), "failure.json")
		if err := bad.Save(path); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
