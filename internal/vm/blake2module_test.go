package vm

// Tests of blake2module.go: Python programs that use _blake2 run with
// orochi and with CPython 3.15, whose outputs must be the same
// (checkHashlibProgram of hashlib_test.go): the digests for every parameter
// up to its maximum and for combinations of them, and every error of the
// parameters. hashlib_test.go tests what BLAKE2 shares with the other
// hashes; blake2_hacl_test.go tests blake2_hacl.go in Go.

import "testing"

// blake2Prelude adds to hashlibPrelude BLAKES: the name, constructor and
// sizes of BLAKE2b and BLAKE2s.
const blake2Prelude = hashlibPrelude + `
BLAKES = [('blake2b', _blake2.blake2b, 64, 64, 16), ('blake2s', _blake2.blake2s, 32, 32, 8)]
`

// TestBlake2Parameters compares the digests for each parameter over its
// range, with data of several lengths.
func TestBlake2Parameters(t *testing.T) {
	checkHashlibProgram(t, blake2Prelude+`
for name, f, maxd, maxk, maxs in BLAKES:
    for ds in range(1, maxd + 1):
        h = f(b'abc', digest_size=ds)
        print(name, 'digest_size', ds, h.digest_size, h.block_size, h.name, h.hexdigest(), len(h.digest()))
    for kl in (0, 1, 2, 16, maxk - 1, maxk):
        key = bytes(range(1, kl + 1))
        for n in (0, 1, 63, 64, 65, 127, 128, 129, 200, 5000):
            h = f(DATA[:n], key=key)
            g = f(key=key)
            for i in range(0, n, 50):
                g.update(DATA[i:min(i + 50, n)])
            assert g.hexdigest() == h.hexdigest()
            print(name, 'key', kl, n, h.hexdigest())
    for sl in range(0, maxs + 1):
        print(name, 'salt', sl, f(b'abc', salt=bytes(range(7, 7 + sl))).hexdigest())
        print(name, 'person', sl, f(b'abc', person=bytes(range(9, 9 + sl))).hexdigest())
    print(name, 'salt zeros', f(b'abc', salt=bytes(maxs)).hexdigest() == f(b'abc').hexdigest())
    for fanout in (0, 1, 2, 16, 255):
        print(name, 'fanout', fanout, f(b'abc', fanout=fanout).hexdigest())
    for depth in (1, 2, 128, 255):
        print(name, 'depth', depth, f(b'abc', depth=depth).hexdigest())
    for leaf in (0, 1, 255, 256, 2 ** 31, 2 ** 32 - 1):
        print(name, 'leaf_size', leaf, f(b'abc', leaf_size=leaf).hexdigest())
    offsets = [0, 1, 2 ** 32 - 1, 2 ** 32, 2 ** 40 + 5, 2 ** 48 - 1]
    if name == 'blake2b':
        offsets += [2 ** 48, 2 ** 63, 2 ** 64 - 1]
    for off in offsets:
        print(name, 'node_offset', off, f(b'abc', node_offset=off).hexdigest())
    for nd in (0, 1, 2, 255):
        print(name, 'node_depth', nd, f(b'abc', node_depth=nd).hexdigest())
    for inner in (0, 1, 20, maxd):
        print(name, 'inner_size', inner, f(b'abc', inner_size=inner).hexdigest())
    for last in (False, True, 0, 1, 'x', ''):
        print(name, 'last_node', repr(last), f(b'abc', last_node=last).hexdigest())
    for n in (0, 1, maxd, 2 * maxd, 5000):
        print(name, 'last_node data', n, f(DATA[:n], last_node=True).hexdigest(), f(DATA[:n], last_node=True, key=b'k').hexdigest())
`)
}

// TestBlake2Combinations compares the digests for combinations of the
// parameters, through the constructor, update in pieces and copies.
func TestBlake2Combinations(t *testing.T) {
	checkHashlibProgram(t, blake2Prelude+`
for name, f, maxd, maxk, maxs in BLAKES:
    i = 0
    for ds in (1, maxd // 2, maxd):
        for key in (b'', b'K', bytes(range(maxk))):
            for salt in (b'', b'salt'[:maxs], bytes(range(100, 100 + maxs))):
                for person in (b'', bytes(range(200, 200 + maxs))):
                    i += 1
                    tree = dict(fanout=i % 3, depth=1 + i % 4, leaf_size=i * 1000,
                                node_offset=i * 77777, node_depth=i % 5,
                                inner_size=i % (maxd + 1), last_node=i % 2 == 0)
                    n = (i * 37) % 600
                    h = f(DATA[:n], digest_size=ds, key=key, salt=salt, person=person, **tree)
                    g = f(digest_size=ds, key=key, salt=salt, person=person, **tree)
                    g.update(DATA[:n // 3])
                    c = g.copy()
                    g.update(DATA[n // 3:n])
                    c.update(DATA[n // 3:n])
                    assert g.hexdigest() == h.hexdigest() == c.hexdigest()
                    c.update(b'more')
                    print(name, i, ds, len(key), len(salt), len(person), n, h.hexdigest(), c.hexdigest(), c.digest_size)
    h = f(string=b'abc', digest_size=20, key=b'key')
    print(name, 'string', h.hexdigest() == f(b'abc', digest_size=20, key=b'key').hexdigest())
    print(name, 'memoryview', f(memoryview(b'abc'), key=memoryview(b'key'), salt=memoryview(b's'), person=memoryview(b'p')).hexdigest())
`)
}

// TestBlake2Errors compares the errors of the parameters, in the order in
// which the constructor checks them.
func TestBlake2Errors(t *testing.T) {
	checkHashlibProgram(t, blake2Prelude+`
for name, f, maxd, maxk, maxs in BLAKES:
    for kw in [dict(digest_size=0), dict(digest_size=-1), dict(digest_size=maxd + 1),
               dict(digest_size=2 ** 31), dict(digest_size=-2 ** 31 - 1), dict(digest_size=1.5),
               dict(digest_size='a'), dict(digest_size=None),
               dict(key=bytes(maxk + 1)), dict(key=bytes(1000)), dict(key='abc'), dict(key=1), dict(key=None),
               dict(salt=bytes(maxs + 1)), dict(salt='abc'), dict(salt=1),
               dict(person=bytes(maxs + 1)), dict(person='abc'),
               dict(fanout=-1), dict(fanout=256), dict(fanout=2 ** 31), dict(fanout='a'),
               dict(depth=0), dict(depth=-1), dict(depth=256), dict(depth=1.0),
               dict(leaf_size=-1), dict(leaf_size=2 ** 32), dict(leaf_size=2 ** 64), dict(leaf_size='a'),
               dict(node_offset=-1), dict(node_offset=2 ** 48), dict(node_offset=2 ** 64 - 1),
               dict(node_offset=2 ** 64), dict(node_offset=1.5),
               dict(node_depth=-1), dict(node_depth=256),
               dict(inner_size=-1), dict(inner_size=maxd + 1), dict(inner_size=2 ** 40),
               dict(last_node=[]),
               # The constructor checks digest_size, salt, person, fanout,
               # depth, leaf_size, node_offset, node_depth, inner_size and
               # the key in that order, after parsing them all.
               dict(digest_size=0, salt=bytes(100), key=bytes(100)),
               dict(salt=bytes(100), person=bytes(100)),
               dict(person=bytes(100), fanout=-1),
               dict(fanout=-1, depth=0),
               dict(depth=0, leaf_size=2 ** 32),
               dict(leaf_size=2 ** 32, node_offset=2 ** 48),
               dict(node_offset=2 ** 48, node_depth=-1),
               dict(node_depth=-1, inner_size=-1),
               dict(inner_size=-1, key=bytes(100)),
               dict(digest_size=0, key='abc'),
               dict(digest_size=0, leaf_size=-1),
               dict(foo=1), dict(data=b'', string=b''),
               dict(usedforsecurity=False, digest_size=maxd)]:
        show(name + str(sorted(kw.items()))[:60], lambda: f(**kw).hexdigest())
    show(name + "(b'', 32)", lambda: f(b'', 32))
    show(name + "(b'a', string=b'b')", lambda: f(b'a', string=b'b'))
    show(name + "('abc')", lambda: f('abc'))
    show(name + "(string='abc')", lambda: f(string='abc'))
    show(name + '(1)', lambda: f(1))
`)
}
