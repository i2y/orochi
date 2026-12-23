# Greenlets that switch in functions that SQLite calls.
import gc
import sqlite3
import threading
import greenlet
from greenlet import getcurrent

G = greenlet.greenlet
main = getcurrent()


def connect(rows=5):
    c = sqlite3.connect(":memory:")
    c.execute("create table t (x)")
    c.executemany("insert into t values (?)", [(i,) for i in range(rows)])
    c.create_function("waits", 1, lambda x: main.switch(x))
    return c


# Several greenlets, each in a call of SQLite of its own, which end in another
# order than they began.
def query(c, name):
    rows = c.execute("select waits(x || ?), x from t order by x", (name,)).fetchall()
    return name, rows


connections = [connect() for i in range(4)]
greenlets = [G(query) for c in connections]
print([g.switch(c, n) for g, c, n in zip(greenlets, connections, "abcd")])
for i in range(4):
    print([greenlets[k].switch("%d%d" % (k, i)) for k in (2, 0, 3, 1)])
print([greenlets[k].switch("end %d" % k) for k in (1, 3, 0, 2)])
print([g.dead for g in greenlets])

# main uses SQLite, with and without a function of its own, while others wait.
c = connect()
g = G(query)
print(g.switch(c, "m"))
other = sqlite3.connect(":memory:")
other.create_function("plus", 2, lambda a, b: a + b)
print(other.execute("select plus(1, 2), group_concat(value, '-') from json_each('[1,2,3]')").fetchall())
# The same connection too.
print(c.execute("select count(*), 'again' from t").fetchall())
print([g.switch(i) for i in range(5)])


# Aggregates, collations, authorizers, progress handlers and traces.
class Aggregate:
    def __init__(self):
        self.values = []

    def step(self, x):
        self.values.append(main.switch(("step", x)))

    def finalize(self):
        return main.switch(("finalize", len(self.values)))


def collation(a, b):
    main.switch(("collation",))
    return (a > b) - (a < b)


def drive(function, *args):
    "Run function in a greenlet, with another one of the same kind between its steps."
    g, h = G(function), G(function)
    said = []
    x, y = g.switch(*args), h.switch(*args)
    while not (g.dead and h.dead):
        if not g.dead:
            said.append(x)
            x = g.switch("v")
        if not h.dead:
            y = h.switch("v")
    return said, x, y


def aggregate():
    c = connect(3)
    c.create_aggregate("agg", 1, Aggregate)
    return c.execute("select agg(x) from t").fetchall()


def ordered():
    c = connect(0)
    c.create_collation("coll", collation)
    c.executemany("insert into t values (?)", [("b",), ("c",), ("a",)])
    r = c.execute("select x from t order by x collate coll").fetchall()
    return r


def authorized():
    c = connect(2)
    c.set_authorizer(lambda *a: main.switch(("authorizer", a[0])) and 0 or 0)
    return c.execute("select x from t").fetchall()


def traced():
    c = connect(1)
    c.set_trace_callback(lambda s: main.switch(("trace", s)))
    return c.execute("select x from t").fetchall()


print(drive(aggregate))
said, x, y = drive(ordered)
print(set(said), x, y)
print(drive(authorized))
print(drive(traced))


# An exception that is thrown into a function that SQLite calls.
c = connect()
g = G(query)
g.switch(c, "t")
try:
    g.throw(ValueError("thrown"))
except sqlite3.OperationalError as e:
    print(repr(e), g.dead)
print(c.execute("select count(*) from t").fetchall())

# A greenlet that is dropped there.
g = G(query)
g.switch(c, "d")
del g
gc.collect()
print(c.execute("select sum(x) from t").fetchall())
c.close()

# Converters, adapters and factories, in the middle of a cursor's work.
sqlite3.register_converter("conv", lambda b: main.switch(("converter", b)))


def converts():
    c = sqlite3.connect(":memory:", detect_types=sqlite3.PARSE_DECLTYPES)
    c.execute("create table t (x conv)")
    c.executemany("insert into t values (?)", ([main.switch(("row", i))] for i in range(3)))
    c.row_factory = lambda cur, row: main.switch(("row factory", row))
    return c.execute("select x from t").fetchall()


print(drive(converts))


# Statements that switch by turns in a function that SQLite calls and between two
# calls of SQLite, and that do not end in the order in which they began.
def rows(name):
    for i in range(3):
        yield (main.switch((name, "row", i)),)


def many(name):
    c = connect(0)
    c.execute("create table u (x)")
    c.create_function("long", 1, lambda x: main.switch((name, "function", x)) + "-" * 100)
    c.executemany("insert into u select waits(long(?) || long('b'))", rows(name))
    c.executescript("insert into u values (waits('c')); insert into u values (waits('d'))")
    return name, c.execute("select replace(x, '-', ''), length(x) from u order by rowid").fetchall()


order = [0, 1, 1, 2, 0, 2, 1, 0, 0, 2, 1, 2, 2, 0, 1]
greenlets = [G(many) for i in range(3)]
said = [g.switch("m%d" % i) for i, g in enumerate(greenlets)]
turn = 0
while not all(g.dead for g in greenlets):
    k = order[turn % len(order)]
    turn += 1
    if not greenlets[k].dead:
        said.append(greenlets[k].switch("%d" % turn))
print(*said, sep="\n")


# A greenlet that waits there when its thread ends, and one when the program does.
def in_thread():
    me = getcurrent()
    c = sqlite3.connect(":memory:")
    c.create_function("waits", 1, lambda x: me.switch(x))
    g = G(lambda: c.execute("select waits(1)").fetchall())
    print("thread", g.switch())
    g.switch(2)
    g = G(lambda: c.execute("select waits(3)").fetchall())
    print("thread", g.switch())
    done.append(c.execute("select 4").fetchall())


done = []
t = threading.Thread(target=in_thread)
t.start()
t.join()
print(done)
c = connect()
last = G(query)
print(last.switch(c, "z"))
