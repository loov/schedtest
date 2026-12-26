package relay

import (
	"fmt"

	"github.com/loov/schedtest/internal/modeltest/testdata/relay/inner"
)

// ErrInner is another name for the error of package inner.
var ErrInner = inner.Err

// These calls deliberately have more arguments than format verbs.
var ErrExtra = fmt.Errorf("text", []any{1}...)
var ErrNilArgs = fmt.Errorf("text", []any(nil)...)
