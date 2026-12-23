package vm

import "testing"

// TestPickleRandomSameAsCPython pickles random data with shared and recursive
// objects, so that opcodes meet the ends of the buffer and of the frames at
// every offset, and reads it back.
func TestPickleRandomSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle, random, hashlib, io

R = random.Random(20261223)
pool = []

def leaf():
    k = R.randrange(16)
    if k == 0: return None
    if k == 1: return R.random() < .5
    if k == 2: return R.randrange(256)
    if k == 3: return R.randrange(-300, 70000)
    if k == 4: return R.choice([255, 256, 65535, 65536, 2**31 - 1, 2**31, -1, -2**31, -2**31 - 1, 2**63 - 1, 2**63, -2**63])
    if k == 5: return R.randrange(-2**80, 2**80)
    if k == 6: return R.random() * 10 ** R.randrange(-5, 20)
    if k == 7: return b'b' * R.choice([0, 1, 3, 255, 256, 400])
    if k == 8: return 'é\u1234' * R.randrange(1, 5)
    if k == 9: return 's' * R.choice([0, 2, 253, 254, 255, 256, 257, 1000])
    if k == 10: return '\udc80x'
    return 'key%d' % R.randrange(10**6)

def make(depth):
    k = R.randrange(12)
    if pool and k < 2: return R.choice(pool)
    if depth == 0 or k < 5: x = leaf()
    elif k == 5: x = tuple([make(depth - 1) for _ in range(R.randrange(6))])
    elif k in (6, 7): x = [make(depth - 1) for _ in range(R.randrange(12))]
    elif k in (8, 9): x = {'k%d' % R.randrange(1000): make(depth - 1) for _ in range(R.randrange(12))}
    elif k == 10: x = {R.randrange(-5, 1000): make(depth - 1) for _ in range(R.randrange(12))}
    else: x = bytearray(b'q' * R.randrange(9))
    pool.append(x)
    if type(x) is list and R.random() < .1: x.append(x)
    return x

class F:
    def __init__(self): self.parts = []
    def write(self, b): self.parts.append(bytes(b))

for n in range(300):
    pool.clear()
    x = [make(5) for _ in range(R.randrange(1, 9))]
    d = []
    for proto in range(6):
        s = pickle.dumps(x, proto)
        f = F(); p = pickle.Pickler(f, proto); p.dump(x)
        size = p.__sizeof__() - object.__sizeof__(p) if n % 10 == 0 else 0
        assert b''.join(f.parts) == s
        y = pickle.loads(s)
        z = pickle.Unpickler(io.BytesIO(s)).load()
        assert pickle.dumps(y, proto) == pickle.dumps(z, proto)
        d.append((len(s), hashlib.md5(s).hexdigest()[:8], len(f.parts), size))
        # Input that ends early.
        for cut in {R.randrange(len(s)) for _ in range(4)}:
            for load in (pickle.loads, lambda b: pickle.load(io.BytesIO(b))):
                try: load(s[:cut])
                except Exception as e: d.append((cut, type(e).__name__, str(e)))
    print(n, d)

# A pickler that keeps its memo and its buffer.
f = F(); p = pickle.Pickler(f)
a = ['one', 'two', ('three', 4)]
for i in range(3):
    p.dump(a); print(f.parts)
    if i == 1: p.clear_memo()
p.fast = True
p.dump(a); print(f.parts)

# The memo changes while an object is being saved.
class C:
    def __init__(self, how): self.how = how
    def __reduce__(self):
        self.how()
        return (str, ('made',))
f = F(); p = pickle.Pickler(f)
s1, s2 = 'first', 'second'
p.dump([s1, C(p.clear_memo), s1, s2, s2]); print(f.parts)
f = F(); p = pickle.Pickler(f)
def other(): p.memo = {}
p.dump((s1, C(other), s1, (s2, s1), s2)); print(f.parts)

# The dict changes while its items are being saved.
for size in (1, 2, 3, 1001):
    d = {i: i for i in range(size)}
    d[0] = C(d.clear)
    try: print(len(pickle.dumps(d)))
    except RuntimeError as e: print(e)
    d = {i: i for i in range(size)}
    d[0] = C(lambda: d.update({'new%d' % i: i for i in range(2000)}))
    try: print(len(pickle.dumps(d)))
    except RuntimeError as e: print(e)
`)
}
