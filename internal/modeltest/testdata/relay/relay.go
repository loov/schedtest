// Package relay lets an importer replace a hook of package inner without
// importing inner itself.
package relay

import "github.com/loov/schedtest/internal/modeltest/testdata/relay/inner"

func two() int { return 2 }

// Install replaces the hook of package inner.
func Install() { inner.SetHook(two) }

// Hook calls the hook of package inner.
func Hook() int { return inner.Hook() }
