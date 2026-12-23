"""Random programs of greenlets: they switch to one another, throw, start new ones, change parents, set trace functions, in generators, contexts
and functions that sorted() calls.

    python3 fuzz.py FIRST N [v]

runs the programs of the seeds FIRST to FIRST + N - 1 and prints a line with a hash of what each did, or all of it with v. orochi and CPython
with greenlet print the same.
"""
import contextvars, hashlib, random, sys
import greenlet
G, Exit = greenlet.greenlet, greenlet.GreenletExit
main = greenlet.getcurrent()
VERBOSE = len(sys.argv) > 3


class E1(Exception): pass
class E2(E1): pass
class B(BaseException): pass


class World:
    def __init__(self, seed):
        self.r = random.Random(seed)
        self.log = []
        self.all = [main]
        self.steps = 0
        self.var = contextvars.ContextVar("v", default=0)

    def name(self, g):
        for i, x in enumerate(self.all):
            if x is g: return i
        return "?"

    def say(self, *a):
        self.log.append((self.name(greenlet.getcurrent()),) + a)

    def state(self, g):
        try: ctx = None if g.gr_context is None else g.gr_context.get(self.var)
        except ValueError as e: ctx = str(e)
        f = g.gr_frame
        return (g.dead, bool(g), self.name(g.parent) if g.parent else None, ctx, f.f_code.co_name if f else None)

    def new(self):
        g = Sub(self.body, None) if self.r.random() < .3 else G(self.body)
        if self.r.random() < .3:
            try: g.parent = self.r.choice(self.all)
            except (ValueError, greenlet.error) as e: self.say("parent", str(e))
        self.all.append(g)
        return g

    def gen(self, depth):
        for i in range(2):
            try: yield self.act(depth + 1)
            finally: self.say("gen", i)

    def value(self, v):
        if isinstance(v, BaseException): return type(v).__name__ + str(v)
        return v if isinstance(v, (int, str, tuple, dict, type(None))) else type(v).__name__

    def act(self, depth):
        r = self.r
        self.steps += 1
        if self.steps > 120: raise B("out of steps")
        k = r.randrange(20)
        if k < 7:
            g = r.choice(self.all)
            args = [(), (self.steps,), (self.steps, "x")][r.randrange(3)]
            self.say("switch", self.name(g), args)
            v = g.switch(*args) if r.random() < .9 else g.switch(*args, k=1)
            self.say("got", self.value(v))
            return v
        if k < 10:
            g = r.choice(self.all)
            e = r.choice([(), (E1,), (E1("v"),), (E2, "arg"), (B,), (Exit,), (Exit("bye"),), (E1, E2("sub")), (E2, None, None)])
            self.say("throw", self.name(g), len(e))
            v = g.throw(*e)
            self.say("got", self.value(v))
            return v
        if k == 10:
            return self.name(self.new())
        if k == 11:
            g = self.new()
            self.say("start", self.name(g))
            v = g.switch(self.steps)
            self.say("started", self.value(v))
            return v
        if k == 12 and depth < 6:
            return [self.value(x) for x in self.gen(depth)]
        if k == 13:
            g = r.choice(self.all)
            self.say("state", self.name(g), self.state(g))
            return None
        if k == 14:
            self.var.set(self.steps); return None
        if k == 15:
            g, p = r.choice(self.all), r.choice(self.all)
            try: g.parent = p
            except (ValueError, AttributeError, greenlet.error) as e: self.say("parent", str(e))
            return None
        if k == 16:
            greenlet.settrace(self.trace if r.random() < .6 else None); return None
        if k == 17:
            raise r.choice([E1, E2, ValueError])("raised %d" % self.steps)
        if k == 18 and depth < 6:
            return sorted([3, 1, 2], key=lambda x: (self.act(depth + 1), x)[1])
        ctx = contextvars.copy_context()
        if k == 19 and depth < 6:
            return ctx.run(self.act, depth + 1)
        return depth

    def trace(self, event, args):
        o, t = args
        self.log.append(("trace", event, self.name(o), self.name(t)))
        if self.r.random() < .03: raise E1("from the trace function")

    def body(self, *args, **kw):
        self.say("body", args, kw)
        for i in range(self.r.randrange(1, 9)):
            try:
                self.act(0)
            except E2 as e:
                self.say("E2", str(e), self.value(e.__context__), self.value(sys.exception()))
                try: self.act(1)
                except E1 as e2: self.say("within", self.value(e2), self.value(e2.__context__))
                self.say("still", self.value(sys.exception()))
            except E1 as e:
                self.say("E1", str(e))
                if self.r.random() < .5: raise
            except Exit as e:
                self.say("exit", str(e))
                if self.r.random() < .8: raise
            finally:
                if self.r.random() < .1: self.say("finally", self.value(sys.exception()))
        self.say("returns", self.value(sys.exception()))
        return self.steps if self.r.random() < .7 else (self.steps, "two")


class Sub(G):
    def __init__(self, run, parent):
        super().__init__(run, parent)

    def __getattribute__(self, n):
        return super().__getattribute__(n)


def program(seed):
    w = World(seed)
    for i in range(12):
        try: w.act(0)
        except BaseException as e: w.say("main", self_value(e))
    greenlet.settrace(None)
    w.steps = -10**9
    for n in range(30):
        left = [g for g in w.all[1:] if g]
        if not left: break
        for g in left:
            w.r = Quiet()
            try: g.throw(B, "the end")
            except BaseException as e: w.say("end", self_value(e))
    w.say([w.state(g) for g in w.all[1:]])
    return w.log


class Quiet(random.Random):
    "No more actions: each act raises."
    def __init__(self): super().__init__(0)
    def randrange(self, *a): return 17 if a == (20,) else 0
    def choice(self, x): return ValueError if ValueError in x else x[0]
    def random(self): return .99


def self_value(e): return type(e).__name__ + " " + str(e)


first, n = int(sys.argv[1]), int(sys.argv[2])
kinds = {}
for seed in range(first, first + n):
    log = program(seed)
    for l in log:
        k = l[1] if len(l) > 1 and isinstance(l[1], str) else "states"
        kinds[k] = kinds.get(k, 0) + 1
    if VERBOSE:
        for l in log: print(l)
    print(seed, len(log), hashlib.sha256(repr(log).encode()).hexdigest()[:16])
print({str(k): v for k, v in kinds.items() if isinstance(k, str)})
