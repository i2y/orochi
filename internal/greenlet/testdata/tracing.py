# greenlet.settrace, and sys.settrace, sys.setprofile and sys.monitoring with
# greenlets.
import sys
import threading
import greenlet
from greenlet import getcurrent

G = greenlet.greenlet
main = getcurrent()
names = {main: "main"}


def name(g):
    return names.get(g, "?")


events = []


def trace(event, args):
    origin, target = args
    events.append("%s %s>%s in %s" % (event, name(origin), name(target), name(getcurrent())))


def flush(label):
    print(label, events)
    events.clear()


def show(label, f, *args, **kwargs):
    try:
        print(label, "->", repr(f(*args, **kwargs)))
    except BaseException as e:
        print(label, "raises", type(e).__name__, e)


def body(*args):
    x = main.switch(args)
    other = G(lambda: main.switch("from other"))
    names[other] = "other"
    other.switch()
    raise ValueError(x)


print(greenlet.settrace(trace), greenlet.gettrace() is trace)
g = G(body)
names[g] = "g"
g.switch(1)
flush("start")
g.switch(2)
flush("to g and on to other")
main.switch(3)
flush("to itself")
show("throw", g.throw, KeyError, "k")
flush("throw")
show("dead", g.switch, 4)
flush("dead")
show("dead throw", g.throw, KeyError, "k")
flush("dead throw")
g = G(body)
names[g] = "g"
show("throw into a new one", g.throw, KeyError, "k")
flush("throw into a new one")
print(greenlet.settrace(None) is trace, greenlet.gettrace())
G(lambda: None).switch()
flush("off")


# A trace function that raises is taken off, and the switch raises.
def bad(event, args):
    raise RuntimeError("bad trace " + event)


def quiet():
    try:
        print("quiet got", main.switch("quiet waits"))
    except RuntimeError as e:
        print("quiet raises", e)
        raise


g = G(quiet)
g.switch()
greenlet.settrace(bad)
show("bad", g.switch, 1)
print(greenlet.gettrace(), g.dead)
g = G(quiet)
greenlet.settrace(bad)
show("bad at the start", g.switch, 1)
print(greenlet.gettrace(), g.dead)


# A trace function that switches.
def switches(event, args):
    greenlet.settrace(None)
    events.append("switches " + event)
    G(lambda: events.append("inside the trace function")).switch()


greenlet.settrace(switches)
show("trace that switches", G(lambda: "result").switch)
flush("trace that switches")
greenlet.settrace(None)


# The trace function belongs to the thread.
def in_thread():
    events.append(repr(greenlet.gettrace()))
    G(lambda: None).switch()


greenlet.settrace(trace)
t = threading.Thread(target=in_thread)
t.start()
t.join()
flush("thread")
greenlet.settrace(None)


# sys.settrace and sys.setprofile are the thread's.
def tracer(frame, event, arg):
    if frame.f_code.co_filename == tracer.__code__.co_filename and frame.f_code.co_name in traced:
        events.append("%s %s %d" % (event, frame.f_code.co_name, frame.f_lineno - frame.f_code.co_firstlineno))
        return tracer
    return None


def child():
    a = 1
    main.switch()
    b = 2
    return a + b


def parent(g):
    g.switch()
    c = 3
    g.switch()
    return c


traced = ("child", "parent")
sys.settrace(tracer)
parent(G(child))
sys.settrace(None)
flush("sys.settrace")


# On and off in another greenlet than the frames that run.
def turns_on():
    sys.settrace(tracer)
    main.switch()
    sys.settrace(None)


def later():
    d = 4
    main.switch()
    d = 5
    return d


traced = ("child", "later")
waiting = G(later)
waiting.switch()
t = G(turns_on)
t.switch()
waiting.switch()
kept = G(child)
kept.switch()
t.switch()
kept.switch()
print("the trace function is", sys.gettrace())
flush("on in another greenlet")


def profiler(frame, event, arg):
    if frame.f_code.co_name in traced:
        events.append("%s %s%s" % (event, frame.f_code.co_name, " " + arg.__name__ if event.startswith("c_") else ""))


waiting = G(later)
waiting.switch()
sys.setprofile(profiler)
waiting.switch()
g = G(child)
g.switch()
sys.setprofile(None)
g.switch()
flush("sys.setprofile")

# sys.monitoring sees the lines of a greenlet that waited when it was turned on
# only once another call has instrumented the code.
mon = sys.monitoring
waiting = G(later)
waiting.switch()
mon.use_tool_id(3, "test")
mon.register_callback(3, mon.events.LINE, lambda code, line: events.append(
    "%s %d" % (code.co_name, line - code.co_firstlineno)) if code.co_name in traced else None)
mon.set_events(3, mon.events.LINE)
waiting.switch()
flush("sys.monitoring, the greenlet that waited")
g = G(child)
g.switch()
mon.set_events(3, 0)
g.switch()
flush("sys.monitoring")
waiting = [G(later) for i in range(3)]
for w in waiting:
    w.switch()
mon.set_events(3, mon.events.LINE | mon.events.PY_RETURN)
waiting[0].switch()
g = G(later)
g.switch()
waiting[1].switch()
mon.set_events(3, 0)
waiting[2].switch()
g.switch()
mon.free_tool_id(3)
flush("sys.monitoring")


# Another greenlet makes the frame jump whose event is reported.
def stops(frame, event, arg):
    if event == "line" and frame.f_code.co_name == "steps" and frame.f_lineno == first + 2:
        main.switch(frame)
    return stops


def steps():
    said = ["one"]
    said.append("two")
    said.append("three")
    return said


main = greenlet.getcurrent()
first = steps.__code__.co_firstlineno
g = greenlet.greenlet(steps)
sys.settrace(stops)
frame = g.switch()
line = frame.f_lineno - first
frame.f_lineno = first + 3
said = g.switch()
sys.settrace(None)
print(line, said)
