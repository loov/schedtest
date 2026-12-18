// Package command defines the exchange between test binaries and schedtest.
package command

// Record identifies the failing test, the schedule that reached it and the
// failure to expect on replay.
//
// A test binary writes Package as the directory it ran in, because it
// cannot know the import path. cmd/schedtest replaces it with the import
// path before saving the record, so saved failure files always hold an
// import path.
//
// OldCause is the cause in the format earlier releases recorded, so
// cmd/schedtest can still match their failure files. It is not saved.
type Record struct {
	Package, Test, Schedule, Cause string
	OldCause                       string `json:",omitempty"`
}
