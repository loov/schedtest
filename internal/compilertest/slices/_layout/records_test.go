package slices

import "testing"

func TestNativeTraces(t *testing.T) {
	t.Run("Push", func(t *testing.T) { checkNativeTraces(t, Push, fixed_Push_machineSSA()) })
	t.Run("Drop", func(t *testing.T) { checkNativeTraces(t, Drop, fixed_Drop_machineSSA()) })
	t.Run("Exchange", func(t *testing.T) { checkNativeTraces(t, Exchange, fixed_Exchange_machineSSA()) })
	t.Run("Roles", func(t *testing.T) { checkNativeTraces(t, Roles, fixed_Roles_machineSSA()) })
	t.Run("Wide", func(t *testing.T) { checkNativeTraces(t, Wide, fixed_Wide_machineSSA()) })
	t.Run("Pop", func(t *testing.T) { checkNativeTraces(t, Pop, fixed_Pop_machineSSA()) })
	t.Run("Branches", func(t *testing.T) { checkNativeTraces(t, Branches, fixed_Branches_machineSSA()) })
	t.Run("Fork", func(t *testing.T) { checkNativeTraces(t, Fork, fixed_Fork_machineSSA()) })
	t.Run("Recursive", func(t *testing.T) { checkNativeTraces(t, Recursive, fixed_Recursive_machineSSA()) })
	t.Run("Diamond", func(t *testing.T) { checkNativeTraces(t, Diamond, fixed_Diamond_machineSSA()) })
	t.Run("Mutual", func(t *testing.T) { checkNativeTraces(t, Mutual, fixed_Mutual_machineSSA()) })
}
