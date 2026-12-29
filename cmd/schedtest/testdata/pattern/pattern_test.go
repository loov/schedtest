package pattern

import (
	"os"
	"testing"
)

func ran(t *testing.T) {
	f, err := os.OpenFile("ran", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(t.Name() + " ")
	f.Close()
}
func TestA(t *testing.T) { ran(t) }
func TestB(t *testing.T) { ran(t) }
func TestC(t *testing.T) { ran(t) }
