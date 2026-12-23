package vm

import "testing"

// TestOutgrownContainersSameAsCPython checks that a dict, set or list which has
// outgrown its first memory, or is cleared, keeps none of the items alive that
// were there.
func TestOutgrownContainersSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc, weakref

class V: pass
def kw(**k): return k
def dead(refs): gc.collect(); return [r() is None for r in refs]

def grow_dict(d):
    for i in range(20): d[i] = i
def grow_set(s): s.update(range(100, 140))
def grow_list(l): l.extend(range(40))
def few_dict(d): d['x'] = 1; d['y'] = 2; d['z'] = 3
def few_set(s): s.add(7); s.add(8)
def few_list(l): l.append(7); l.append(8); l.append(9)

def dicts(vs):
    k = ['a', 'b', 'c', 'd', 'e'][:len(vs)]
    yield dict(zip(k, vs))
    yield {**dict(zip(k, vs))}
    yield dict(zip(k, vs)).copy()
    yield kw(**dict(zip(k, vs)))
    yield {i: v for i, v in enumerate(vs)}
    yield {v: v for v in vs}
    if len(vs) == 1: yield {'a': vs[0]}; yield {5: vs[0]}; yield kw(a=vs[0]); yield {vs[0]: 1}
    if len(vs) == 3: yield {'a': vs[0], 'b': vs[1], 'c': vs[2]}; yield kw(a=vs[0], b=vs[1], c=vs[2]); yield {'a': vs[0], 2: vs[1], None: vs[2]}
def sets(vs):
    yield set(vs)
    yield {*vs}
    yield {v for v in vs}
    yield set(vs).copy()
    if len(vs) == 1: yield {vs[0]}
    if len(vs) == 3: yield {vs[0], vs[1], vs[2]}
def lists(vs):
    yield list(vs)
    yield [*vs]
    yield [v for v in vs]
    yield vs[:]
    if len(vs) == 1: yield [vs[0]]
    if len(vs) == 3: yield [vs[0], vs[1], vs[2]]

def drop_dict(d):
    for k in list(d):
        if k in ('a', 'b', 'c', 'd', 'e') or isinstance(d[k], V): del d[k]
def drop_set(s):
    for k in list(s):
        if isinstance(k, V): s.remove(k)
def drop_list(l): l[:] = [x for x in l if not isinstance(x, V)]

for name, make, grows, drop in (('dict', dicts, (few_dict, grow_dict), drop_dict), ('set', sets, (few_set, grow_set), drop_set), ('list', lists, (few_list, grow_list), drop_list)):
    for n in (1, 2, 3, 5):
        for how in range(2 * len(grows) + 1):
            kinds = len(list(make([V() for _ in range(n)])))
            for kind in range(kinds):
                vs = [V() for _ in range(n)]
                refs = [weakref.ref(v) for v in vs]
                for i, c in enumerate(make(vs)):
                    if i == kind: break
                del vs
                if how == 0: c.clear()
                else:
                    grows[(how - 1) % len(grows)](c)
                    if how > len(grows): c.clear()
                    else: drop(c)
                print(name, n, how, kind, dead(refs), len(c))
`)
}
