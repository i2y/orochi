package vm

import "testing"

// TestStaticAttributesSameAsCPython covers __static_attributes__: the names
// that the methods of a class body store to as self.X
// (_PyCompile_MaybeAddStaticAttributeToClass), in every kind of target, and
// those of classes of the frozen and the embedded modules.
func TestStaticAttributesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class A:
    def f(self, cm, other):
        self.z = self.y = 1
        self.a, [self.b, *self.c] = 1, (2, 3)
        for self.d in (): pass
        with cm as self.e: pass
        with cm as (self.f1, self.f2): pass
        self.g: int = 1
        self.h: int
        self.i += 1
        self.j[0] = 1
        self.k.l = 1
        del self.m
        other.n = 1
        self.__private = 1
        self.z = 2
        [0 for self.o in ()]
        def inner():
            self.p = 1
        lambda: [0 for self.q in ()]
        class B:
            self.r = 1
            def g(self):
                self.s = 1
        return B
    async def g(self):
        async for self.t in self: pass
        async with self as self.u: pass
    @staticmethod
    def h(self):
        self.v = 1
    def i(this):
        this.w = 1
    self = None
    if self:
        self.x = 1
print(A.__static_attributes__)
class E: pass
print(E.__static_attributes__)
self = E()
def f():
    self.a = 1
f()

import codecs, os, _sitebuiltins, functools, json.decoder, dataclasses
for c in (codecs.IncrementalDecoder, codecs.StreamReader, os._Environ, _sitebuiltins._Printer,
          functools.cached_property, functools.singledispatchmethod, json.decoder.JSONDecoder,
          dataclasses.Field):
    print(c, c.__static_attributes__)
`)
}
