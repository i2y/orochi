//go:build darwin || linux

package vm

import "testing"

// TestWeakrefManyToOne: many weak references to one object are made, dropped and
// cleared without a step over the others for each: the first one made keeps its place,
// and the list does not grow with those that are gone.
func TestWeakrefManyToOne(t *testing.T) {
	l := &weakrefList{}
	made := make([]*PyWeakReference, 5000)
	for i := range made {
		made[i] = &PyWeakReference{}
		l.insert(0, made[i])
		if l.refs[0].Value() != made[0] {
			t.Fatalf("the first weak reference has moved when number %d was made", i+1)
		}
	}
	for i := range 1000 {
		newest := made[len(made)-1]
		if wr, at := l.next(0); wr != newest || at != 0 {
			t.Fatalf("the head of the list is not the newest weak reference, %d are removed", i)
		}
		l.remove(newest)
		made = made[:len(made)-1]
	}
	if n := len(l.refs); n != len(made) || l.refs[0].Value() != made[0] {
		t.Errorf("%d places for %d weak references", n, len(made))
	}
	clear(made[1:cap(made)])
	for range 50 {
		for range 1000 {
			l.insert(0, &PyWeakReference{})
		}
		collectGoGarbage()
	}
	if n := cap(l.refs); n > 20000 {
		t.Errorf("%d places after 50000 weak references that are gone, at most 1000 at a time", n)
	}
	if wr, _ := l.next(0); wr != made[0] || len(l.refs) != 1 {
		t.Errorf("%d places for one weak reference", len(l.refs))
	}
}

// TestWeakrefManyToOneSameAsCPython: the order of the list and of the callbacks.
func TestWeakrefManyToOneSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref
class O: pass
class R(weakref.ref): pass
o, ran = O(), []
plain = weakref.ref(o); proxy = weakref.proxy(o)
def make(i): r = (R if i % 5 == 0 else weakref.ref)(o, lambda r: ran.append(i)); return r
refs = {i: make(i) for i in range(3000)}
for i in range(0, 3000, 3): del refs[i]
gc.collect()
print(weakref.getweakrefcount(o))
refs.update((i, make(i)) for i in range(3000, 5000))
for i in range(4000, 5000): del refs[i]
gc.collect()
number = {id(r): i for i, r in refs.items()}
print([number.get(id(r)) for r in weakref.getweakrefs(o)] == [None, None] + sorted(refs, reverse=True))
print(weakref.getweakrefs(o)[0] is plain)
del o; gc.collect()
print(len(ran), ran == sorted(refs, reverse=True), plain())
`)
}
