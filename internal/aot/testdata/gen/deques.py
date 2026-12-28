# collections.deque: the constructor, the methods, the items, comparisons and
# loops over one.

from collections import deque
from collections import deque as Ring

def there_and_back(n: int):
    a = deque(range(1, n + 1))
    b = a.copy()
    c = deque()
    while b:
        c.append(b.popleft())
    while c:
        b.append(c.pop())
    a.reverse()
    return a != b, a == b, len(a), a, b, c

def ring(n: int, most: int):
    d = Ring(maxlen=most)
    for i in range(n):
        d.append(i)
        if i % 3 == 0:
            d.appendleft(-i)
    return d, len(d), d.maxlen

def of(v: list[int]):
    d = deque(v)
    return d, d.pop(), d.popleft(), d

def of_floats(v: list[float], most: int):
    d = deque(v, most)
    s = 0.0
    while d:
        s = s * 2.0 + d.popleft()
    return s, d

def made(s: str, t: tuple[int, ...], n: int):
    return deque(s), deque(t, n), deque(t, maxlen=n), deque({1: 2, 3: 4}), deque(enumerate(t)), deque([s, t, None]), deque(deque(t))

def items(v: list[int], i: int, x: int):
    d = deque(v)
    a = d[i]
    d[i] = x
    d[-1] += 1
    return a, d, d[0], d[-1]

def changes(v: list[int], n: int):
    d = deque(v)
    d.rotate(n)
    a = d.copy()
    d.rotate()
    d.extend(v)
    d.extendleft(v)
    d.extend(d)
    b = d.copy()
    d.clear()
    return a, b, d, len(d), not d, a == b, a != d

def bounded(v: list[int], most: int):
    d = deque(v, maxlen=most)
    e = d.copy()
    d.extend([7, 8, 9])
    e.extendleft((7, 8, 9))
    e.extend(e)
    return d, e, d == e

def loops(v: list[int]):
    d = deque(v)
    s = 0
    for x in d:
        s = s * 3 + x & 0xFFFF
    for i, x in enumerate(d):
        s ^= i * x & 0xFFFF
    for x, y in zip(d, v):
        s += x == y
    return s, sum(d), list(d), tuple(d), sorted(d), [x + 1 for x in d], max(d, default=None)

def changed(v: list[int]):
    d = deque(v)
    for x in d:
        if x == 3:
            d.append(x)
    return d

def bfs(width: int, height: int):
    seen = {(0, 0)}
    todo = deque([(0, 0, 0)])
    last = 0
    while todo:
        x, y, last = todo.popleft()
        for dx, dy in ((1, 0), (0, 1), (-1, 0), (0, -1)):
            a, b = x + dx, y + dy
            if 0 <= a < width and 0 <= b < height and (a, b) not in seen and a * b % 7 != 6:
                seen.add((a, b))
                todo.append((a, b, last + 1))
    return last, len(seen)

def josephus(n: int, k: int):
    d = deque(range(n))
    out = []
    while len(d) > 1:
        d.rotate(-k)
        out.append(d.pop())
    return out, d

def mixed(a, b):
    d = deque([1, 2])
    d.append(a)
    d.appendleft(b)
    x = d.pop()
    y = d.popleft()
    return x, y, d, x in d

def nested(v: list[int]):
    d = deque()
    for x in v:
        d.append(deque([x, x]))
    n = 0
    while d:
        e = d.popleft()
        n += e.pop() - len(e)
    return n

class Queue:
    def __init__(self):
        self.items = deque()

    def put(self, x):
        self.items.append(x)

    def get(self):
        if not self.items:
            return None
        return self.items.popleft()

def queue(n: int):
    q = Queue()
    s = 0
    for i in range(n):
        q.put(i)
        q.put(i * 2)
        s += q.get()
    return s, len(q.items), q.items

def total(d: deque[int]):
    s = 0
    while d:
        s += d.pop()
    return s

def loose(d, x):
    d.append(x)
    d.appendleft(x)
    return d.pop(), d.popleft(), len(d)
