// Translated from CPython 3.14.6 Objects/dictobject.c: the insertion-order
// behavior of the dicts that Python/symtable.c uses.
//
// orochi: this is only the small ordered mapping symtable.c needs, not a
// translation of CPython's dict implementation. Lookup uses a Go map and the
// entries slice keeps CPython's insertion order.

package symtable

// orderedMap is a string-keyed insertion-ordered map.
type orderedMap[V any] struct {
	entries []orderedMapEntry[V]
	index   map[string]int
}

type orderedMapEntry[V any] struct {
	key   string
	value V
}

func newOrderedMap[V any]() *orderedMap[V] {
	return &orderedMap[V]{index: make(map[string]int)}
}

func (m *orderedMap[V]) Len() int {
	if m == nil {
		return 0
	}
	return len(m.entries)
}

func (m *orderedMap[V]) Get(key string) (V, bool) {
	var zero V
	if m == nil {
		return zero, false
	}
	i, ok := m.index[key]
	if !ok {
		return zero, false
	}
	return m.entries[i].value, true
}

// Set inserts key at the end, or replaces its value in place.
func (m *orderedMap[V]) Set(key string, value V) {
	if i, ok := m.index[key]; ok {
		m.entries[i].value = value
		return
	}
	m.index[key] = len(m.entries)
	m.entries = append(m.entries, orderedMapEntry[V]{key: key, value: value})
}

// Delete removes key. Reinserting it appends it, as in a Python dict.
func (m *orderedMap[V]) Delete(key string) bool {
	i, ok := m.index[key]
	if !ok {
		return false
	}
	delete(m.index, key)
	copy(m.entries[i:], m.entries[i+1:])
	m.entries = m.entries[:len(m.entries)-1]
	for j := i; j < len(m.entries); j++ {
		m.index[m.entries[j].key] = j
	}
	return true
}

// Keys returns the keys in insertion order.
func (m *orderedMap[V]) Keys() []string {
	if m == nil {
		return nil
	}
	keys := make([]string, len(m.entries))
	for i, ent := range m.entries {
		keys[i] = ent.key
	}
	return keys
}

// Items calls f for every item in insertion order.
func (m *orderedMap[V]) Items(f func(string, V) bool) {
	if m == nil {
		return
	}
	// CPython mutates only values while symtable.c iterates these dicts, never
	// inserts or deletes, so a snapshot is not needed for fidelity here; it is
	// still cheap insurance against accidental structural mutation.
	entries := append([]orderedMapEntry[V](nil), m.entries...)
	for _, ent := range entries {
		if !f(ent.key, ent.value) {
			return
		}
	}
}
