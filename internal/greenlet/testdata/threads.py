# Greenlets and threads.
import re
import threading
import greenlet
from greenlet import getcurrent, GreenletExit

G = greenlet.greenlet
main = getcurrent()


def show(label, f, *args, **kwargs):
    try:
        print(label, "->", re.sub("0x[0-9a-f]+", "0x", repr(f(*args, **kwargs))))
    except BaseException as e:
        print(label, "raises", type(e).__name__, re.sub("0x[0-9a-f]+", "0x", str(e)))


def run(f, *args):
    t = threading.Thread(target=f, args=args)
    t.start()
    t.join()


def text(g):
    return re.sub("0x[0-9a-f]+", "0x", repr(g))


# Each thread has a main greenlet.
seen = []
run(lambda: seen.append((getcurrent(), getcurrent() is getcurrent(), getcurrent().parent)))
print(seen[0][0] is main, seen[0][1:], text(seen[0][0]), seen[0][0].dead, bool(seen[0][0]))
show("switch to the main greenlet of a dead thread", seen[0][0].switch)


def waits():
    try:
        r = getcurrent().parent.switch("waits")
        print("waits got", r)
        return r
    except BaseException as e:
        print("waits caught", type(e).__name__, e)
        raise
    finally:
        print("waits ends")


# A greenlet of another thread that runs.
g_main = G(waits)
g_main.switch()
g_new = G(waits)


def other():
    show("suspended", g_main.switch, 1)
    show("throw", g_main.throw, ValueError, "x")
    show("new", g_new.switch)
    show("main", main.switch)
    print(text(g_main), g_main.dead, g_main.gr_frame.f_code.co_name)
    print(text(main), text(g_new))
    show("context of main", lambda: main.gr_context)
    show("set context of main", lambda: setattr(main, "gr_context", None))
    show("frame of main", lambda: main.gr_frame)
    g = G(waits)
    show("parent of another thread, new", lambda: setattr(g, "parent", g_main))
    print(text(g.parent) == text(g_main))
    g = G(waits)
    g.switch()
    show("parent of another thread, started", lambda: setattr(g, "parent", g_main))
    show("parent main of another thread, started", lambda: setattr(g, "parent", main))
    g.switch("end")
    g_new.parent = getcurrent()
    show("new after its parent changed", g_new.switch)
    g_new.switch("end of new")


run(other)
print(g_main.switch("still works"))

# A greenlet that was made in one thread and not started runs in the thread
# of its parent.
made = []
run(lambda: made.append(G(lambda: "made elsewhere")))
print(text(made[0]), made[0].dead)
show("its thread is gone", made[0].switch)
made[0].parent = main
show("with another parent", made[0].switch)

# A thread that ends with suspended greenlets that others still hold.
held = []


def leaves():
    def body():
        getcurrent().parent.switch()
        print("never")
    g = G(body)
    g.switch()
    held.append(g)


run(leaves)
show("switch to one of a dead thread", held[0].switch)
show("throw to one of a dead thread", held[0].throw, ValueError, "x")
print(held[0].dead, bool(held[0]), text(held[0]))

# Many threads with many greenlets that switch to one another.
results = []


def many(n):
    me = getcurrent()
    total = []

    def body(i):
        for j in range(20):
            total.append((i, me.switch(j)))
        return i
    gs = [G(body) for _ in range(10)]
    for i, g in enumerate(gs):
        g.switch(i)
    for j in range(20):
        for g in gs:
            g.switch(n)
    results.append((len(total), {v for _, v in total}, all(g.dead for g in gs)))


ts = [threading.Thread(target=many, args=(n,)) for n in range(8)]
for t in ts:
    t.start()
for t in ts:
    t.join()
print(sorted(results, key=repr))

# threading.local is the thread's.
local = threading.local()
local.x = "main"


def reads():
    old = getattr(local, "x", None)
    local.x = "changed"
    return old


print(G(reads).switch(), local.x, threading.current_thread() is G(threading.current_thread).switch())

# A lock that one greenlet takes and another gives back.
lock = threading.RLock()


def takes():
    with lock:
        main.switch("holds the lock")
    return "released"


g = G(takes)
print(g.switch(), lock.acquire(blocking=False), lock._is_owned())
lock.release()
print(g.switch(), lock._is_owned())
