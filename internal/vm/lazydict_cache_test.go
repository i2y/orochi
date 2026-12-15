package vm

import "testing"

// TestMethodLazyDictCacheSameAsCPython checks method calls through the
// cacheAttrMethodLazyDict kind (CPython's LOAD_ATTR_METHOD_LAZY_DICT): a
// method of OrderedDict, of a subclass, of io.BytesIO, of functools.partial
// and of a function, each cached while the instance has no dict and then
// shadowed by an instance attribute, by a dict made through __dict__ or
// vars(), or by an assigned __dict__; a site that sees several types; and a
// class attribute changed after caching.
func TestMethodLazyDictCacheSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `import collections, functools, io
O = collections.OrderedDict

def call_get(o):
    return o.get(1)

od = O({1: 'a'})
r = [call_get(od) for _ in range(30)]
od.get = lambda k: ('shadow', k)
r.append(call_get(od))
del od.get
r.append(call_get(od))
print(r[0], r[-2:], len(set(r)))

class OSub(O):
    def m(self):
        return 'class m'
s1, s2 = OSub(), OSub()
def call_m(o):
    return o.m()
r = [call_m(s1) for _ in range(30)]
s2.m = lambda: 'instance m'
r += [call_m(s2), call_m(s1)]
s1.__dict__
r.append(call_m(s1))
vars(s1)['m'] = lambda: 'via vars'
r.append(call_m(s1))
print(r[0], r[-4:])

# a site that sees several types
def call_keys(o):
    return list(o.keys())
class DSub(dict): pass
objs = [O(a=1), {'b': 2}, DSub(c=3), OSub(d=4)]
print([call_keys(o) for _ in range(10) for o in objs][-4:])
objs[0].keys = lambda: ['shadowed']
objs[3].keys = lambda: ['shadowed sub']
print([call_keys(o) for o in objs])

# io.BytesIO and functools.partial have dict fields of their own
b = io.BytesIO(b'xyz')
def call_getvalue(o):
    return o.getvalue()
r = [call_getvalue(b) for _ in range(30)]
b.getvalue = lambda: b'shadow'
r.append(call_getvalue(b))
print(r[0], r[-1])

p = functools.partial(int, '10')
def call_reduce(o):
    return o.__reduce__()
r = [type(call_reduce(p)[0]).__name__ for _ in range(30)]
p.__reduce__ = lambda: 'shadow reduce'
r.append(call_reduce(p))
print(r[0], r[-1])

# a function's own dict
def fn(): pass
def call_get_(o):
    return o.__get__(1)
r = [type(call_get_(fn)).__name__ for _ in range(30)]
fn.__get__ = lambda *a: 'shadow get'
r.append(call_get_(fn))
print(r[0], r[-1])

# __dict__ replaced by another dict
s3 = OSub()
r = [call_m(s3) for _ in range(30)]
s3.__dict__ = {'m': lambda: 'replaced dict'}
r.append(call_m(s3))
print(r[0], r[-1])

# class attribute changed after caching (type version)
OSub.m = lambda self: 'new class m'
print(call_m(OSub()))
`)
}
