// Tests of the _uuid module (uuidmodule.go).

package vm

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"runtime"
	"testing"
	"time"
)

// TestUUIDGenerateTime compares the module and the parts of its UUIDs that
// are the same for every UUID of a machine.
func TestUUIDGenerateTime(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the attributes of CPython's module are those of its build")
	}
	checkSameAsCPython(t, `
import _uuid, uuid, time
print(sorted(vars(_uuid).keys() - {'__file__'}), _uuid.__doc__)
print(_uuid.has_uuid_generate_time_safe, _uuid.has_stable_extractable_node)
f = _uuid.generate_time_safe
print(f.__name__, f.__doc__, f.__text_signature__, f.__self__ is _uuid)
for args in ((1,), (1, 2)):
    try:
        f(*args)
    except TypeError as e:
        print(e)
try:
    f(a=1)
except TypeError as e:
    print(e)
b, status = f()
u = uuid.UUID(bytes=b)
print(type(b), len(b), status, u.version, u.variant)
v = uuid.uuid1()
print(v.version, v.is_safe, v.node == u.node, v.time > u.time)
print(abs((v.time - 0x01b21dd213814000) / 1e7 - time.time()) < 60)
print(len({uuid.uuid1() for _ in range(5000)}))
`)
}

// TestUUIDTimeState checks the generator that makes the UUIDs where the C
// library does not: the layout of version 1, and times that grow when the
// clock stands still or goes back.
func TestUUIDTimeState(t *testing.T) {
	var st uuid_time_state
	node := [6]byte{1, 2, 3, 4, 5, 6}
	calls := 0
	get := func() [6]byte { calls++; return node }
	now := time.Date(2026, 12, 22, 1, 2, 3, 400, time.UTC)
	// From uuid.uuid1() of Lib/uuid.py for this time and node.
	first := st.generate_time(now, get)
	if got := fmt.Sprintf("%x", first[:8]); got != "4c7db784fda311f1" {
		t.Errorf("times: %s", got)
	}
	if first[8]>>6 != 0b10 || [6]byte(first[10:]) != node {
		t.Errorf("UUID %x", first)
	}
	low := binary.BigEndian.Uint32(first[:])
	for i, d := range []time.Duration{0, 0, -time.Hour, time.Microsecond} {
		u := st.generate_time(now.Add(d), get)
		want := low + uint32(i) + 1
		if d > 0 {
			want = low + 10
		}
		if got := binary.BigEndian.Uint32(u[:]); got != want || !bytes.Equal(u[4:], first[4:]) {
			t.Errorf("%d: UUID %x, want the time %x", i, u, want)
		}
	}
	if calls != 1 {
		t.Errorf("the node was asked for %d times", calls)
	}
}
