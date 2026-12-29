package compiler

import (
	"fmt"

	"github.com/loov/schedtest/internal/gosource"
)

// input pairs a source file with its name for package checking.
type input struct {
	name string
	data []byte
}

func checkExternalDirectives(name string, data []byte) error {
	fs, file := parseDirectives(name, data)
	if file == nil {
		return nil
	}
	if err := gosource.CheckDirectives(fs, file); err != nil {
		return err
	}
	for _, group := range file.Comments {
		for _, c := range group.List {
			switch tag, _, _ := gosource.Directive(c.Text); tag {
			case "actor", "atomic", "native", "queued", "scenario", "state":
				return fmt.Errorf("schedtest: %v: external test packages cannot hold //schedtest:%s; move it to a test file of the package", fs.Position(c.Pos()), tag)
			}
		}
	}
	return nil
}
