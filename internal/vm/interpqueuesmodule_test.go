package vm

import "testing"

// TestInterpQueuesPutAfterRemoval checks that a queue keeps what is put
// after the last item was removed with the interpreter that put it, while
// an item of another interpreter stays. CPython writes to the freed item
// there, so this compares with no reference.
func TestInterpQueuesPutAfterRemoval(t *testing.T) {
	out, errs, _ := runOrochi(`
import _interpreters, _interpqueues as Q
REMOVE = 1
q = Q.create(0, REMOVE, -1)
Q.put(q, "a")
i = _interpreters.create()
_interpreters.run_string(i, f"import _interpqueues as Q; Q.put({q}, 'b')")
print(Q.get_count(q))
_interpreters.destroy(i)
print(Q.get_count(q))
Q.put(q, "c")
print(Q.get_count(q), Q.get(q)[0], Q.get(q)[0])
`)
	if want := "2\n1\n2 a c\n"; out != want || errs != "" {
		t.Errorf("got %q, want %q\n%s", out, want, errs)
	}
}
