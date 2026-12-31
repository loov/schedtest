package search

import (
	"fmt"
	"reflect"
)

func CheckPlan[S comparable](machine *Machine[S]) error {
	m := reflect.ValueOf(machine).Elem()
	for _, row := range MachineHooks {
		if row.Use&notInPlan == 0 {
			continue
		}
		hook := m.FieldByName(row.Name)
		if hook.Kind() == reflect.Slice && hook.Len() == 0 {
			continue // an empty list adds no checks
		}
		if !hook.IsZero() {
			return fmt.Errorf("schedtest: replay with goroutines cannot check %s", row.Name)
		}
	}
	if len(machine.bind.Goals) > 0 {
		return fmt.Errorf("schedtest: replay with goroutines cannot check Cover")
	}

	return nil
}

func CheckStep[S comparable](m *Machine[S], before S, c Choice, after S) error {
	return m.checkStep(before, c, after)
}
func DiagnosePlan[S comparable](m *Machine[S], f *Failure, o Options) { m.diagnose(f, o, false) }
