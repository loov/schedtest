package absent

import (
	"testing"

	_ "github.com/loov/schedtest"
)

func TestSkipped(t *testing.T) { t.Skip() }
