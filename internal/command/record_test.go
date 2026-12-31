package command

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordBytes(t *testing.T) {
	dir := t.TempDir()
	r := Record{Scheduling: Model, Package: "pkg", Test: "Test", Schedule: "0", Cause: "panic: \xff"}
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
		r := Record{Scheduling: saved, Schedule: "[]"}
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
}

func TestInvalidRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "failure.json")
	for _, data := range []string{
		`{"Scheduling":"machine"}`,
		fmt.Sprintf(`{"Version":%d,"Scheduling":"native"}`, version-1),
		fmt.Sprintf(`{"Version":%d,"Scheduling":"model"}`, version+1),
		fmt.Sprintf(`{"Version":%d}`, version),
		fmt.Sprintf(`{"Version":%d,"Scheduling":"future"}`, version),
	} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("loading %s: %v", data, err)
		}
	}
}

func TestMissingReportDirectory(t *testing.T) {
	r := Record{Scheduling: Model, Package: "lost", Test: "Test", Schedule: "[]", Cause: "boom"}
	err := r.Report(filepath.Join(t.TempDir(), "missing"))
	if err == nil || !strings.Contains(err.Error(), `"Cause": "boom"`) {
		t.Errorf("missing failure record on report error: %v", err)
	}
}
