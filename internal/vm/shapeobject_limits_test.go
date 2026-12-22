package vm

import "testing"

// TestShapesOfManyNames: the shapes of a type do not grow with the names that a
// program gives to its attributes.
func TestShapesOfManyNames(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import random
class C: pass
rnd = random.Random(1)
for i in range(3000):
    c = C()
    d = {f"n{rnd.randrange(3000)}": j for j in range(5)}
    for k, v in d.items(): setattr(c, k, v)
    assert vars(c) == d
class D: pass
keys = list("abcdefgh")
for i in range(5000):
    rnd.shuffle(keys)
    c = D()
    for k in keys: setattr(c, k, k * 2)
    assert list(vars(c)) == keys and all(getattr(c, k) == k * 2 for k in keys)
`); err != "" {
		t.Fatal(err)
	}
	for _, name := range []string{"C", "D"} {
		root := asType(g.get(name)).shapeRoot
		if n := len(root.transitions); n == 0 || n > maxShapeTransitions {
			t.Errorf("%s: %d transitions", name, n)
		}
		if root.made > maxTypeShapes {
			t.Errorf("%s: %d shapes", name, root.made)
		}
	}
}
