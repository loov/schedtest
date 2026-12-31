package native

import (
	"fmt"
	"testing"
)

func TestModelOnly(t *testing.T) {
	s := new(Scenario)
	for name, call := range map[string]func(){
		"Cover":   func() { s.Cover("goal", nil) },
		"LeadsTo": func() { s.LeadsTo("response", nil, nil) },
		"Can":     func() { s.Can(nil) },
		"Waiters": func() { s.Waiters(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if got := fmt.Sprint(recover()); got != "schedtest: "+name+" requires a compiled model" {
					t.Fatalf("unexpected panic: %v", got)
				}
			}()
			call()
		})
	}
}
