package visited

// Slot points to a snapshot by ID. A matching fingerprint still requires
// comparing the original key.
type Slot[T ~uint32] struct {
	Hash uint32 // zero marks an empty slot
	ID   T
}

// GrowSlots doubles the probe table without copying the keys. Both encoded model
// states and typed snapshots keep their keys in separate pages.
func GrowSlots[T ~uint32](old []Slot[T]) []Slot[T] {
	slots := make([]Slot[T], 2*len(old))
	mask := len(slots) - 1
	for _, slot := range old {
		if slot.Hash == 0 {
			continue
		}
		i := int(slot.Hash) & mask
		for slots[i].Hash != 0 {
			i = (i + 1) & mask
		}
		slots[i] = slot
	}
	return slots
}
