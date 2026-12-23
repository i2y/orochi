# The events of functions that wait, in a greenlet or in a call, while sys.settrace
# or the events of a tool are switched. CPython instruments only the code that
# runs: the functions of a waiting greenlet keep the events that they had, and
# those that waited before the first tool have none until they are entered again.
import sys
import types
import greenlet

M = sys.monitoring
E = M.events
ALL = E.LINE | E.PY_RETURN | E.PY_START
main = greenlet.getcurrent()
events = []


def inner(wait):
    wait()
    return 1


def body(wait):
    x = inner(wait)
    y = 2
    for i in range(2):
        y += i
    return y


def other():
    return [i for i in range(3)]


def trace(frame, event, arg):
    code = frame.f_code
    if code.co_name in ("body", "inner"):
        events.append(f"{event}-{code.co_name[0]}{frame.f_lineno - code.co_firstlineno}")
    return trace


def callback(tool, event):
    def call(code, *args):
        if code.co_name in ("body", "inner"):
            line = args[0] - code.co_firstlineno if event == "line" else ""
            events.append(f"{tool}{event}-{code.co_name[0]}{line}")
    return call


for tool in 3, 4:
    M.use_tool_id(tool, f"tool {tool}")
    M.register_callback(tool, E.LINE, callback(tool, "line"))
    M.register_callback(tool, E.PY_RETURN, callback(tool, "return"))
    M.register_callback(tool, E.PY_START, callback(tool, "start"))


def on():
    sys.settrace(trace)


def off():
    sys.settrace(None)


def tool(events, tool=3):
    return lambda: M.set_events(tool, events)


def local(events):
    return lambda: M.set_local_events(3, code_of_body, events)


CASES = {
    "trace stays": (on,),
    "trace off and on": (on, off, on),
    "trace off, code, on": (on, off, other, on),
    "trace off": (on, off),
    "trace on": (off, on),
    "trace off, with a tool": (on, tool(E.PY_RETURN), off),
    "tool stays": (tool(ALL),),
    "tool off and on": (tool(ALL), tool(0), tool(ALL)),
    "tool off, code, on": (tool(ALL), tool(0), other, tool(ALL)),
    "tool off, other events": (tool(E.LINE), tool(0), tool(E.PY_RETURN)),
    "tool off": (tool(ALL), tool(0)),
    "tool on": (tool(0), tool(ALL)),
    "tool less": (tool(ALL), tool(E.PY_RETURN)),
    "tool on, less": (tool(0), tool(ALL), tool(E.PY_RETURN)),
    "second tool on": (tool(ALL), tool(ALL, 4)),
    "one tool for another": (tool(E.LINE), tool(E.LINE, 4), tool(0)),
    "local events": (tool(0), local(ALL)),
    "local events off": (local(ALL), local(0)),
    "local events off, with a tool": (local(E.LINE), tool(E.PY_START), local(0)),
}


def in_greenlet(body, first, *then):
    g = greenlet.greenlet(lambda: body(main.switch))
    first()
    g.switch()
    for step in then:
        step()
    g.switch()


def in_call(body, first, *then):
    def wait():
        for step in then:
            step()
    first()
    body(wait)


for name, steps in CASES.items():
    for way in in_call, in_greenlet:
        if name == "tool off" and way is in_greenlet:
            # CPython still has the PY_RETURN events, although no tool is on.
            continue
        # The code objects are new for each case.
        namespace = dict(globals())
        namespace["inner"] = types.FunctionType(inner.__code__.replace(), namespace)
        function = types.FunctionType(body.__code__.replace(), namespace)
        code_of_body = function.__code__
        events.clear()
        way(function, *steps)
        sys.settrace(None)
        M.set_events(3, 0)
        M.set_events(4, 0)
        M.set_local_events(3, code_of_body, 0)
        print(name, way.__name__, *events)
