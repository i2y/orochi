package vm

import (
	"testing"
)

// TestInstanceAttributeRoom checks the attributes of instances whose class has
// learned how many they get: classes of 1 to 40 attributes, instances that get
// more, fewer or others than those before them, attributes that are set, deleted
// and set again, and a __dict__ taken in the middle of the constructor.
func TestInstanceAttributeRoom(t *testing.T) {
	checkSameAsCPython(t, `
def make(n):
    ns = {}
    exec('class K:\n    def __init__(self, x):\n' + ''.join(f'        self.a{i} = x + {i}\n' for i in range(n)), ns)
    return ns['K']
for n in (1, 3, 4, 5, 6, 8, 9, 12, 13, 29, 30, 31, 40):
    K = make(n)
    objs = [K(j) for j in range(5)]
    for o in objs:
        o.more = 1
        o.a0 = 'zero'
    print(n, [sum(v for v in vars(o).values() if type(v) is int) for o in objs], list(vars(objs[-1]))[-3:], len(objs[0].__dict__))

class V:
    def __init__(self, names):
        for i, k in enumerate(names):
            setattr(self, k, i)
for names in ('abc', 'abcdefgh', 'ab', 'hgfedcba', '', 'abcdefghijklmnopqrstuvwxyzABCDEFGH', 'a', 'abcdef', 'ba'):
    for _ in range(3):
        v = V(names)
        v.z = names
        print(vars(v))

class D:
    def __init__(self, how):
        self.a = 1
        self.b = 2
        if how == 1:
            self.d = self.__dict__
        elif how == 2:
            del self.a
        elif how == 3:
            self.__dict__ = {'x': 0}
        self.c = 3
        self.e = 4
        self.f = 5
        self.g = None
for how in (0, 1, 2, 3) * 3:
    d = D(how)
    if how == 1:
        print(d.d is d.__dict__, len(d.d))
        d.d = None
    print(how, vars(d))

class S(D):
    __slots__ = ('s',)
    e = property(lambda self: self.c, lambda self, v: setattr(self, 'E', v))
    def __init__(self, how):
        self.s = how
        super().__init__(how)
        self.t = self.u = self.v = self.w = how
for how in (0, 2, 3) * 2:
    print(vars(S(how)), S(how).s, S(how).e)

class R:
    def __init__(self, n):
        self.a = n
        if n:
            self.next = R(n - 1)
        self.b = self.c = self.d = self.e = self.f = n
r = R(5)
while r.a:
    print(list(vars(r)), r.b, r.f)
    r = r.next
`)
}

// TestInstanceAttributeAllocations checks that a constructor that sets twelve
// attributes makes room for them once.
func TestInstanceAttributeAllocations(t *testing.T) {
	ext, root := &instExt{}, &instanceShape{index: -1}
	shapes := make([]*instanceShape, 12)
	for i, parent := 0, root; i < len(shapes); i++ {
		shapes[i] = &instanceShape{parent: parent, index: i, count: i + 1}
		parent = shapes[i]
	}
	fill := func() {
		ext.shape, ext.shapeValues = root, nil
		for i, s := range shapes {
			appendShapeValue(ext, s, MakeInt(int64(i)))
		}
	}
	// Every instance that grows teaches the class a larger number.
	for range shapes {
		fill()
	}
	if n := testing.AllocsPerRun(100, fill); n != 1 {
		t.Errorf("%v allocations for twelve attributes, want 1", n)
	}
	if len(ext.shapeValues) != len(shapes) || cap(ext.shapeValues) != len(shapes) || !Is(ext.shapeValues[11], MakeInt(11)) {
		t.Errorf("%d attributes in room for %d", len(ext.shapeValues), cap(ext.shapeValues))
	}
}
