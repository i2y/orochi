package vm

import "testing"

// A slice of an Element whose step is as large as sys.maxsize selects one child:
// the position after it is past every index.
func TestElementLongSteps(t *testing.T) {
	checkSameAsCPython(t, `
import sys
from _elementtree import Element, SubElement
import copy
def make(n):
    e = Element('r')
    for i in range(n): SubElement(e, 'c%d' % i)
    return e
for s in (slice(1, None, sys.maxsize), slice(3, None, 2**62), slice(None, None, sys.maxsize), slice(-1, None, -sys.maxsize), slice(2, None, -2**62), slice(1, 4, sys.maxsize - 1)):
    e = make(5)
    print(s, [c.tag for c in e[s]], end=' ')
    del e[s]
    print([c.tag for c in e])
    e = make(5)
    e[s] = [Element('n')]
    print([c.tag for c in e])
`)
}

// copy.deepcopy() of an Element whose child adds children to it copies those
// too, and each child of the copy is an element.
func TestElementDeepcopyGrows(t *testing.T) {
	checkChild(t, `
import copy
from _elementtree import Element
class E(Element):
    def __deepcopy__(self, memo):
        for i in range(30): r.append(Element('n'))
        return Element('copy')
r = Element('r')
r.extend([Element('a'), E('b'), Element('c')])
c = copy.deepcopy(r)
print(len(r), len(c), [x.tag for x in c][:5], len(list(c.iter())))
`, "33 33 ['a', 'copy', 'c', 'n', 'n'] 34\n", "", 0)
}
