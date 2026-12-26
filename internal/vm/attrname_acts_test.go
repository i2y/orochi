package vm

import "testing"

// An attribute name of a subclass of str that has its own __hash__ or __eq__ is
// looked up and stored by these, once for a class with its bases and once for the
// dict of an instance.
func TestAttributeNamesThatAct(t *testing.T) {
	checkSameAsCPython(t, `class S0(str): pass
class S(str):
    def __hash__(s): print('hash', str(s)); return str.__hash__(s)
    def __eq__(s,o): print('eq', str(s), o); return str.__eq__(s,o)
class C: pass
def t(f):
    try: print(repr(f()))
    except Exception as e: print(type(e).__name__, e)
o=C(); setattr(o, S0('q'), 1); setattr(o,'r',2); print([type(k).__name__ for k in vars(o)])
for n in ('b','zz'):
    print('--', n)
    o=C(); o.a=1; o.b=2
    t(lambda: getattr(o,S(n),'no')); print('set'); t(lambda: setattr(o,S(n),3)); print('del'); t(lambda: delattr(o,S(n))); print([type(k).__name__ for k in vars(o)])
print('type'); t(lambda: setattr(C,S('w'),3)); print([type(k).__name__ for k in vars(C) if k=='w']); t(lambda: getattr(C,S('w'))); t(lambda: delattr(C,S('w')))
class H(str):
    def __hash__(s): return 1
o=C(); setattr(o,H('b'),5); t(lambda: o.b); t(lambda: vars(o)); t(lambda: getattr(o,H('b')))
`)
}
