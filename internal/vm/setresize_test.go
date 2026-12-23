package vm

import "testing"

// TestSetResizeSameAsCPython checks that a set's order of iteration and
// contents are the same as CPython's across the resizes of its table: growth
// from the small table through every size, rebuilds that drop dummies (the
// small table rebuilt in place, and a large table shrinking back into the
// small one), and the comprehension, copy and update paths that build a set
// of ten or more keys.
func TestSetResizeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
# growth: after each addition the order of iteration is CPython's
s = set()
for i in range(0, 300, 3):
    s.add(i * 7919 % 1009)
    if i % 12 == 0:
        print(len(s), list(s)[:12])
print(sorted(s) == sorted(set(list(s))), len(s))

# str keys (the hash is randomised, so only the sorted content is shown)
s = set()
for i in range(100):
    s.add("k%d" % i)
    if i in (4, 5, 6, 20, 21, 22, 84, 85):
        print(i, len(s), sorted(s)[:3])

# the small table rebuilt in place to drop dummies: add and discard keys that
# do not reuse a slot until the table has only dummies and virgin slots
for start in (set(), {1}, {1, 2}, {1, 2, 3}):
    s = set(start)
    for i in range(100, 160):
        s.add(i)
        s.discard(i)
        print(i, sorted(s), list(s))
        s.add(i + 1000)
        s.discard(i + 1000)
    print(sorted(s), list(s), len(s))

# a large table shrinking into the small table
s = set(range(40))
print(list(s)[:10], len(s))
for i in range(3, 40):
    s.discard(i)
print(list(s))
s.add(100); s.add(200); s.add(300)
print(list(s))
for i in range(50):
    s.add(1000 + i)
    s.discard(1000 + i)
print(list(s), len(s))

# comprehensions, copies, unions, frozensets of ten or more keys
tpl = tuple(range(10))
for _ in range(3):
    c = {x for x in tpl}
    print(c, len(c), c == set(tpl), c.copy() == c)
    print(list({x * 3 for x in range(11)}), list({x for x in range(5)} | {x for x in range(5, 12)}))
f = frozenset(range(33))
print(list(f)[:8], list(f.union(range(100, 105)))[:8], list(f - {1, 2, 3})[:8])

# mutation while a set of many keys is built through a subclass
class S(set):
    pass
x = S(range(20))
x.add(99)
print(list(x), type(x.copy()).__name__)

# pop empties through a shrinking table
s = set(range(30))
out = []
while s:
    out.append(s.pop())
print(out)
`)
}

// TestSetResizeClearsTables checks that a table made by a resize holds only
// what was put in it, and that the small table of a set that has outgrown it
// keeps no key alive (set_table_resize makes the new table empty without
// clearing a table that make has just zeroed).
func TestSetResizeClearsTables(t *testing.T) {
	ts := newTestThreadState(t)
	s := mustOK(t, ts, PySet_New(ts, NULL))
	so := asSet(s)
	check := func(step string) {
		t.Helper()
		n := 0
		for i := range so.table {
			if !so.table[i].key.IsNULL() && !so.table[i].key.same(dummy) {
				n++
			}
		}
		if n != so.used || len(so.table) != so.mask+1 {
			t.Errorf("%s: %d keys in the table, used %d, table of %d, mask %d", step, n, so.used, len(so.table), so.mask)
		}
		if !sameTable(so.table, so.smalltable[:]) {
			for i := range so.smalltable {
				if !so.smalltable[i].key.IsNULL() || so.smalltable[i].key.hash() != 0 {
					t.Errorf("%s: small table entry %d is %v, hash %d, while the set has a large table", step, i, so.smalltable[i].key.value(), so.smalltable[i].key.hash())
				}
			}
		}
	}
	for i := int64(0); i < 200; i++ {
		if PySet_Add(ts, s, MakeInt(i*37)) != 0 {
			t.Fatalf("PySet_Add: %s", formatExceptionForPanic(ts))
		}
		check("grow")
	}
	for i := int64(0); i < 200; i++ {
		if r := PySet_Discard(ts, s, MakeInt(i*37)); r != 1 {
			t.Fatalf("PySet_Discard(%d) = %d", i*37, r)
		}
		check("discard")
	}
	if PySet_Add(ts, s, MakeInt(5)) != 0 || PySet_Add(ts, s, MakeInt(6)) != 0 {
		t.Fatal("PySet_Add")
	}
	check("after")
	if PySet_Clear(ts, s) != 0 {
		t.Fatal("PySet_Clear")
	}
	for i := 0; i < 40; i++ {
		if PySet_Add(ts, s, MakeInt(int64(1000+i))) != 0 || PySet_Discard(ts, s, MakeInt(int64(1000+i))) != 1 {
			t.Fatal("add and discard")
		}
		check("churn")
	}
	if PySet_Clear(ts, s) != 0 {
		t.Fatal("PySet_Clear")
	}
	check("clear")

	// the small table is rebuilt in place when dummies fill it: an add and
	// a discard of keys that do not meet, with at most one key in the set
	// when the fifth slot is used
	one := mustOK(t, ts, PySet_New(ts, NULL))
	so = asSet(one)
	rebuilt := 0
	for i := 0; i < 60; i++ {
		fill := so.fill
		key := MakeInt(int64(2000 + i*13))
		if PySet_Add(ts, one, key) != 0 || PySet_Discard(ts, one, key) != 1 {
			t.Fatal("add and discard")
		}
		if so.fill < fill {
			rebuilt++
		}
		check("rebuild")
		if so.used != 0 || !sameTable(so.table, so.smalltable[:]) {
			t.Fatalf("rebuild: used %d, small table %v", so.used, sameTable(so.table, so.smalltable[:]))
		}
	}
	if rebuilt == 0 {
		t.Error("the small table was never rebuilt")
	}
}
