package vm

import "testing"

// TestDatastackChunkSize checks the size of the chunks of a thread's data
// stack, CPython's 16 KiB of pointers, and that frames that cross from
// chunk to chunk, and frames bigger than a chunk, keep their registers.
func TestDatastackChunkSize(t *testing.T) {
	if datastackChunkValues != 2048 {
		t.Fatalf("datastackChunkValues = %d, want 2048 (CPython's 16 KiB chunk of pointers)", datastackChunkValues)
	}
	ts := &ThreadState{}
	first := _PyThreadState_PushFrame(ts, 1)
	if got := len(ts.datastack.data); got != datastackChunkValues {
		t.Fatalf("the first chunk holds %d Values, want %d", got, datastackChunkValues)
	}
	_PyThreadState_PopFrame(ts, first)

	// Frames of 300 registers, then one bigger than a chunk, then more of
	// 300: each frame lies in one chunk, and what it holds stays while the
	// frames above it come and go.
	sizes := []int{}
	for range 20 {
		sizes = append(sizes, 300)
	}
	sizes = append(sizes, 3*datastackChunkValues+5)
	for range 20 {
		sizes = append(sizes, 300)
	}
	var frames []*_PyInterpreterFrame
	for i, n := range sizes {
		frame := _PyThreadState_PushFrame(ts, n)
		if len(frame.localsplus) != n {
			t.Fatalf("frame %d has %d registers, want %d", i, len(frame.localsplus), n)
		}
		for j := range frame.localsplus {
			frame.localsplus[j] = PyLong_FromLong(int64(i*100000 + j))
		}
		frames = append(frames, frame)
	}
	chunks := 0
	for chunk := ts.datastack; chunk != nil; chunk = chunk.previous {
		chunks++
	}
	if chunks < 4 {
		t.Errorf("the frames took %d chunks, want at least 4", chunks)
	}
	for i := len(frames) - 1; i >= 0; i-- {
		frame := frames[i]
		for j, v := range frame.localsplus {
			if got := PyLong_AsLong(nil, v); got != int64(i*100000+j) {
				t.Fatalf("register %d of frame %d holds %d, want %d", j, i, got, i*100000+j)
			}
		}
		_PyThreadState_PopFrame(ts, frame)
	}
	if ts.datastack.previous != nil || ts.datastack.top != 0 {
		t.Errorf("after the pops the data stack is at %d in a chunk after another, want the first chunk empty", ts.datastack.top)
	}
}

// TestDatastackChunksRecursionLimit runs the recursion of
// TestDatastackChunksSameAsCPython past the recursion limit, against the
// output of CPython 3.14.6: depth recurses through a call with *pad, which
// CPython 3.15.3 is no oracle for (see checkRecursionLimitProgram).
func TestDatastackChunksRecursionLimit(t *testing.T) {
	checkRecursionLimitProgram(t, `
import sys

def depth(n, *pad):
    a = b = c = d = e = f = g = h = n
    if n == 0:
        return 0
    return 1 + depth(n - 1, *pad)

limit = sys.getrecursionlimit()
print(depth(limit - 50))
print(depth(limit - 50, *range(200)))
try:
    depth(limit + 10)
except RecursionError as e:
    print('RecursionError', e)
`, "950\n"+
		"950\n"+
		"RecursionError maximum recursion depth exceeded\n")
}

// TestDatastackChunksSameAsCPython runs code whose frames fill many chunks
// of the data stack: recursion up to just under the recursion limit
// (TestDatastackChunksRecursionLimit goes past it), frames bigger than a
// chunk, generators and coroutines that suspend across chunks, and
// threads, each with a data stack of its own.
func TestDatastackChunksSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, threading

def depth(n, *pad):
    a = b = c = d = e = f = g = h = n
    if n == 0:
        return 0
    return 1 + depth(n - 1, *pad)

limit = sys.getrecursionlimit()
print(depth(limit - 50))
print(depth(limit - 50, *range(200)))

# A frame of more than 2048 locals, bigger than a chunk, called from deep
# frames and calling into deep ones.
names = ['v%d' % i for i in range(3000)]
src = 'def big(k):\n'
src += ''.join('    %s = k + %d\n' % (n, i) for i, n in enumerate(names))
src += '    r = depth(k) if k < 300 else big(k - 300)\n'
src += '    return r + ' + ' + '.join(names[::500]) + '\n'
ns = {'depth': depth}
exec(src, ns)
big = ns['big']
print(big(299), big(899))

def nest(k):
    if k == 0:
        return big(100)
    return nest(k - 1) + 1
print(nest(400))

# Generators whose frames were pushed in many chunks, resumed in another
# order.
def gen(k, *pad):
    x = k
    while True:
        got = yield x
        x += got + len(pad)

def make(k):
    if k == 0:
        return []
    gs = make(k - 1)
    g = gen(k, *range(k % 7 * 100))
    next(g)
    gs.append(g)
    return gs

gs = make(300)
total = 0
for g in reversed(gs):
    total += g.send(1)
for g in gs[::3]:
    total += g.send(2)
print(total)

def deepgen(k):
    if k == 0:
        yield 0
        return
    for v in deepgen(k - 1):
        yield v + 1
print(sum(deepgen(500)))

# Coroutines driven by send, awaiting through deep chains.
class Step:
    def __await__(self):
        v = yield 'step'
        return v

async def co(k, *pad):
    if k == 0:
        return await Step()
    return 1 + await co(k - 1, *pad)

c = co(300, *range(50))
print(c.send(None))
try:
    c.send(7)
except StopIteration as e:
    print('done', e.value)

# Threads, each with a data stack of its own.
results = {}
def work(i):
    results[i] = (depth(400 + i, *range(i * 10)), big(i), sum(deepgen(200)))
threads = [threading.Thread(target=work, args=(i,)) for i in range(8)]
for t in threads:
    t.start()
for t in threads:
    t.join()
print(sorted(results.items()))
`)
}
