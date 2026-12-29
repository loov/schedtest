package absent

import (
	_ "github.com/loov/schedtest"
	"testing"
)

func TestSkipped(t *testing.T) { t.Skip() }
