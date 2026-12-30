package slices

import "testing"

func TestNativeTraces(t *testing.T) {
	t.Run("Push", func(t *testing.T) { checkNativeTraces(t, Push, snapshot_Push_machineSSA()) })
	t.Run("Drop", func(t *testing.T) { checkNativeTraces(t, Drop, snapshot_Drop_machineSSA()) })
	t.Run("Exchange", func(t *testing.T) { checkNativeTraces(t, Exchange, snapshot_Exchange_machineSSA()) })
	t.Run("Roles", func(t *testing.T) { checkNativeTraces(t, Roles, snapshot_Roles_machineSSA()) })
	t.Run("Wide", func(t *testing.T) { checkNativeTraces(t, Wide, snapshot_Wide_machineSSA()) })
	t.Run("Pop", func(t *testing.T) { checkNativeTraces(t, Pop, snapshot_Pop_machineSSA()) })
	t.Run("Branches", func(t *testing.T) { checkNativeTraces(t, Branches, snapshot_Branches_machineSSA()) })
	t.Run("Fork", func(t *testing.T) { checkNativeTraces(t, Fork, snapshot_Fork_machineSSA()) })
	t.Run("Recursive", func(t *testing.T) { checkNativeTraces(t, Recursive, snapshot_Recursive_machineSSA()) })
	t.Run("Diamond", func(t *testing.T) { checkNativeTraces(t, Diamond, snapshot_Diamond_machineSSA()) })
	t.Run("Mutual", func(t *testing.T) { checkNativeTraces(t, Mutual, snapshot_Mutual_machineSSA()) })
}
