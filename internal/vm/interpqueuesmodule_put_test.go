package vm

import "testing"

// TestInterpqueueDestroyedInPut destroys a queue while the object that is
// put into it is pickled, from the same thread and from another one.
// CPython spins with the GIL.
func TestInterpqueueDestroyedInPut(t *testing.T) {
	checkChild(t, interpLifePrologue+`
class P:
    def __init__(self, f):
        self.f = f
    def __reduce__(self):
        self.f()
        return int, (5,)
q = Q.create(2, 2)
print(step(Q.put, q, P(lambda: Q.destroy(q))))
q = Q.create(2, 2)
print(step(Q.put, q, P(lambda: th(lambda: Q.destroy(q)).join())))
q = Q.create(1, 2)
print(step(Q.put, q, P(lambda: Q.put(q, 9))), step(Q.get, q)[1][0], step(Q.put, q, P(gc.collect)), step(Q.get, q)[1][0])
Q.destroy(q)
print(Q.list_all())
`, `('QueueNotFoundError', 'queue 1 not found')
('QueueNotFoundError', 'queue 2 not found')
('QueueFull', 'queue 3 is full') 9 ('ok', None) 5
[]
`, "", 0)
}
