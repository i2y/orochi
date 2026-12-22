package gentest_test

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest"
)

// TestDefs calls the functions of the module defs in all the ways that their
// defs allow: methods of an instance, of a subclass's and of the class,
// static and class methods, properties, special methods that the interpreter
// calls, defaults left out, replaced and given by name, a function that a
// decorator wraps, and one made anew by each call of another.
func TestDefs(t *testing.T) {
	_, c := kernelCompare(t, `
import traceback
import defs
from defs import Point, Sub

def show(name, call):
    try:
        r = call()
        print(name, type(r).__name__, r if not isinstance(r, Point) else 'point')
    except Exception as e:
        print(name, 'raises', ''.join(traceback.format_exception(e)))

M = 2**63 - 1
p, s = Point(), Sub()
for i in range(3):
    for a, b in ((1, 2), (M, 1), (True, 2), (1.5, 2), ('a', 'b'), (None, 1)):
        show('add', lambda: p.add(a, b))
        show('add of a subclass', lambda: s.add(a, b))
        show('add of the class', lambda: Point.add(s, a, b))
        show('add of no point', lambda: Point.add(a, a, b))
        show('add by name', lambda: p.add(b=a, a=b))
    show('add of too few', lambda: p.add(1))
    show('add of too many', lambda: p.add(1, 2, 3))
    show('same', lambda: (p.same(p), p.same(s), p.same(None), Point.same(None, None)))
    show('me', lambda: (p.me() is p, s.me() is s, Point.me(5)))
    show('none_or', lambda: (p.none_or(None, 5), p.none_or(0, 5), p.none_or(p, -M - 1)))
    show('step', lambda: (p.step(1), p.step(1, 5), p.step(1, times=4), p.step(by=3, n=2), s.step(0, 0, 0)))
    show('static', lambda: (p.twice(4), Point.twice(M), s.twice(-1)))
    show('class method', lambda: (p.cls(1) is Point, s.cls(1) is Sub, Point.cls(2) is Point))
    show('property', lambda: (p.one, s.one))
    show('len', lambda: (len(p), len(s), bool(p)))
    show('plus', lambda: (p + 1, p + M, s + 0))
    show('plus of a str', lambda: p + 'x')
    show('inner', lambda: (Point.Inner().neg(3), Point.Inner().neg(-M - 1)))
    f = defs.make_adder()
    show('adder', lambda: (f(1), f(1, 2), f(b=1, a=M), defs.make_adder()(3)))
    show('decorated', lambda: (defs.decorated(3), defs.decorated(n=4), defs.decorated(M)))
    show('in_if', lambda: defs.in_if(1))
    show('in_try', lambda: defs.in_try(1.0))
    show('typed', lambda: (defs.typed(1), defs.typed.__type_params__[0].__name__))
    show('defaults', lambda: (defs.defaults(1), defs.defaults(2, 3), defs.defaults(2, c=1.5), defs.defaults(2, d=False), defs.defaults(M)))
    show('anything', lambda: (defs.anything(1, 2), defs.anything(None, 'x'), defs.anything(y=p, x=1) is p))
    show('is_none', lambda: (defs.is_none(None), defs.is_none(0), defs.is_none(p), defs.is_none(False)))
    show('is_same', lambda: (defs.is_same(p, p), defs.is_same(p, s), defs.is_same(1, True), defs.is_same(None, None)))
    show('first_known', lambda: (defs.first_known(None, 1), defs.first_known(0, 1), defs.first_known(p, M)))
    show('pass_on', lambda: defs.pass_on(1, 2.0, True, [1, 2]))
    show('pass_none', lambda: defs.pass_none(3))
    show('keeps', lambda: (defs.keeps(p, 1) is p, defs.keeps('x', M), defs.keeps(None, 0)))
defs.defaults.__defaults__ = (100, 0.25, True)
show('defaults replaced', lambda: (defs.defaults(1), defs.defaults(1, 1)))
del Point.step.__defaults__
show('no defaults', lambda: p.step(1))
Point.add = lambda self, a, b: 'replaced'
show('replaced', lambda: (p.add(1, 2), s.add(1, 2)))
`)
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.DefsModule {
			continue
		}
		for _, fn := range reports[i].Accepted() {
			if n := c.entries[funcIndex(m.Name+"."+fn.QualName)]; n == 0 && fn.Name != "not_made" {
				t.Errorf("the compiled code of %s did not run", fn.QualName)
			}
		}
		for _, v := range reports[i].Verdicts {
			// The defs that make functions, and the wrapper of the
			// decorator, which has a free variable, are not compiled.
			if !v.Accepted && v.QualName != "make_adder" && !strings.HasPrefix(v.QualName, "twice_called") {
				t.Errorf("%s is rejected: %s: %s", v.QualName, v.Reason, v.Message)
			}
		}
	}
}
