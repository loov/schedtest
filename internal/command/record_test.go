package command

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestRecordBytes(t *testing.T) {
	dir := t.TempDir()
	r := Record{Version: version, Package: "pkg", Test: "Test", Schedule: "0", Cause: "panic: \xff", OldCause: "panic: \xfe"}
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
