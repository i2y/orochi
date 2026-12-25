package vm

import (
	"strings"
	"testing"
)

// TestQueuesHoldQueues ends interpreters, queues and channels that have items
// whose release frees a queue. A thread that waits for a mutex that it has
// locked itself shows its stack after a minute.
func TestQueuesHoldQueues(t *testing.T) {
	const begin = `
import _interpreters as I, _interpqueues as Q, _interpchannels as C, faulthandler, gc, sys
from concurrent.interpreters import _queues as K
faulthandler.dump_traceback_later(60, exit=True)
def queues(): gc.collect(); return len(Q.list_all())
def channels(): gc.collect(); return len(C.list_all())
def run(i, src, **ids):
    r = I.exec(i, 'import _interpchannels as C\nfrom concurrent.interpreters import _queues as K\n' + src, ids)
    if r: print(r.formatted)
`
	for _, tt := range []struct{ name, src, want string }{
		{"a queue in a queue", `
for unbound in K.UNBOUND, K.UNBOUND_ERROR, K.UNBOUND_REMOVE:
    outer = K.create()
    i = I.create()
    run(i, 'o = K.Queue(o); o.put(K.create(), unbounditems=[K.UNBOUND, K.UNBOUND_ERROR, K.UNBOUND_REMOVE][n]); o.put([1])',
        o=outer.id, n=[K.UNBOUND, K.UNBOUND_ERROR, K.UNBOUND_REMOVE].index(unbound))
    print(outer.qsize(), queues(), end=' ')
    I.destroy(i)
    print(outer.qsize(), queues())
    Q.destroy(outer.id)
`, "2 2 2 1\n2 2 2 1\n2 2 1 1\n"},
		{"a queue in itself", `
outer = K.create()
outer.put(outer)
i = I.create()
run(i, 'o = K.Queue(o); o.put(o)', o=outer.id)
print(outer.qsize(), queues())
I.destroy(i)
print(outer.qsize(), queues())
`, "2 1\n2 1\n"},
		{"a queue in a queue at the end", `
outer = K.create()
outer.put(K.create())
print(outer.qsize(), queues())
`, "1 2\n"},
		{"a channel in a channel", `
outer = C.create(1)
C.send(outer, b'y', blocking=False)
i = I.create()
run(i, 'C.send(o, C.create(1), blocking=False); C.send(o, b"x", blocking=False)', o=int(outer))
print(channels())
I.destroy(i)
print(channels(), C.get_count(outer))
C.close(outer, force=True)
C.destroy(outer)
print(channels())
`, "2\n1 1\n0\n"},
		{"a channel in a channel at the end", `
outer = C.create(1)
C.send(outer, C.create(1), blocking=False)
print(channels())
`, "2\n"},
		{"a queue in a channel", `
outer = C.create(3)
i = I.create()
run(i, 'C.send(o, K.create(), blocking=False)', o=int(outer))
print(queues())
I.destroy(i)
print(queues())
for end in lambda: C.close(outer, force=True), lambda: C.destroy(outer):
    outer = C.create(3)
    C.send(outer, K.create(), blocking=False)
    print(queues(), end=' ')
    end()
    print(queues())
outer = C.create(3)
C.send(outer, K.create(), blocking=False)
print(queues(), end=' ')
del outer
import time
while queues(): time.sleep(.001)
print(0)
`, "1\n0\n1 0\n1 0\n1 0\n"},
		{"a channel in a queue", `
outer = K.create()
i = I.create()
run(i, 'K.Queue(o).put(C.create(3))', o=outer.id)
print(channels(), queues())
I.destroy(i)
print(outer.qsize(), queues())
outer.put(C.create(3))
Q.destroy(outer.id)
print(queues())
`, "1 1\n1 1\n0\n"},
		{"an item that is freed in the interpreter that made it", `
outer = K.create()
i = I.create()
run(i, 'K.Queue(o).put(K.create()); import gc; gc.collect()', o=outer.id)
print(queues())
Q.destroy(outer.id)
run(i, 'for i in range(1000): pass')
print(queues())
c = C.create(3)
run(i, 'C.send(c, K.create(), blocking=False); import gc; gc.collect()', c=int(c))
print(queues())
C.close(c, force=True)
run(i, 'for i in range(1000): pass')
print(queues())
I.destroy(i)
`, "2\n0\n1\n0\n"},
	} {
		t.Run(strings.ReplaceAll(tt.name, " ", "_"), func(t *testing.T) {
			checkChildProgram(t, begin+tt.src, tt.want)
		})
	}
}
