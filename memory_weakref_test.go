package orochi

import (
	"context"
	"runtime/debug"
	"testing"
)

// TestMemoryLimitDroppedReferents: a program near the limit gets no MemoryError
// for the memory that the callbacks of weak references to dropped objects let
// go.
func TestMemoryLimitDroppedReferents(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import weakref
class C: pass
blocks = {}
def finalize(): o = C(); weakref.finalize(o, len, bytes(20 << 20))
def callback():
    o = C()
    def drop(r): del blocks[r]
    blocks[weakref.ref(o, drop)] = bytes(20 << 20)
def key():
    d[C()] = bytes(20 << 20)
d = weakref.WeakKeyDictionary()
`); err != nil {
		t.Fatal(err)
	}
	setTestMemoryLimit(t, 100<<20)
	for _, name := range []string{"finalize", "callback", "key"} {
		if err := it.Exec(context.Background(), "for i in range(30): "+name+"()"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
