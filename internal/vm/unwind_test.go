package vm

import "testing"

// TestUnwindCleanupRunsOnceSameAsCPython checks the protected ranges of the
// paths on which a return, break or continue unwinds blocks: from the point
// where codegen_unwind_fblock pops a block (POP_BLOCK), the block's handler
// no longer covers the code, so an exception that its finally body or its
// __exit__ raises there propagates past it instead of running the cleanup
// a second time. The cases cover try/finally, with and async with, except
// handlers and their `as` names, a finally body that a return leaves while
// it handles an exception, except*, a retry loop inside a finally body (the
// shape of asyncio.Condition.wait, whose loop never ended before), and the
// normal completion of a named handler in a class body whose namespace
// refuses the deletion of the name.
func TestUnwindCleanupRunsOnceSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
log = []

def show(f, *args):
    log.clear()
    try:
        r = f(*args)
        if hasattr(r, "send"):
            try:
                while True:
                    r.send(None)
            except StopIteration as e:
                r = e.value
        log.append("returned %r" % (r,))
    except Exception as e:
        log.append("raised %r context %r" % (e, e.__context__))
    log.append("exc_info %r" % (sys.exception(),))
    print(f.__name__, " / ".join(log))

def ret_finally():
    try:
        return 1
    finally:
        log.append("fin")
        raise KeyError("r")

def break_finally():
    for i in range(2):
        try:
            break
        finally:
            log.append("fin")
            raise KeyError("b")

def continue_finally():
    for i in range(1):
        try:
            continue
        finally:
            log.append("fin")
            raise KeyError("c")

class CM:
    def __enter__(self):
        return self
    def __exit__(self, *a):
        log.append("exit %s" % (a[0].__name__ if a[0] else None))
        raise KeyError("x")

def ret_with():
    with CM():
        return 1

def break_with():
    for i in range(2):
        with CM():
            break

def continue_with():
    for i in range(1):
        with CM():
            continue

class ACM:
    async def __aenter__(self):
        return self
    async def __aexit__(self, *a):
        log.append("aexit %s" % (a[0].__name__ if a[0] else None))
        raise KeyError("ax")

async def ret_async_with():
    async with ACM():
        return 1

def ret_in_handler():
    try:
        raise ValueError("v")
    except ValueError as e:
        try:
            return 1
        finally:
            log.append("fin %r" % (sys.exception(),))
            raise KeyError("e")

def ret_from_handler_outer_finally():
    try:
        try:
            raise ValueError("v")
        except ValueError as e:
            return 1
    finally:
        log.append("fin %r" % (sys.exception(),))
        raise KeyError("h")

def ret_nested():
    try:
        try:
            return 1
        finally:
            log.append("inner")
            raise KeyError("n")
    finally:
        log.append("outer")

def ret_inner_except():
    try:
        try:
            return 1
        except KeyError:
            log.append("inner except")
    finally:
        log.append("fin")
        raise KeyError("t")

def ret_exceptional_finally():
    try:
        try:
            raise ValueError("v")
        finally:
            return 1
    finally:
        log.append("outer %r" % (sys.exception(),))
        raise KeyError("f")

def ret_star_body():
    try:
        try:
            return 1
        except* KeyError:
            log.append("star except")
    finally:
        log.append("fin")
        raise KeyError("s")

def loop_in_finally():
    try:
        return True
    finally:
        err = None
        n = 0
        while True:
            n += 1
            if n > 3:
                log.append("SPIN")
                break
            try:
                if n == 1:
                    raise KeyError("first")
                log.append("acquired")
                break
            except KeyError as e:
                err = e
        if err is not None:
            try:
                raise err
            finally:
                err = None

class Stop(Exception):
    pass

def acquire(state):
    log.append("acquire locked=%s" % state["locked"])
    if not state["locked"]:
        state["locked"] = True
        return True
    yield "waiting"
    state["locked"] = True
    return True

def wait(state):
    try:
        yield "notified"
        return True
    finally:
        err = None
        while True:
            try:
                yield from acquire(state)
                break
            except Stop as e:
                err = e
        if err is not None:
            try:
                raise err
            finally:
                err = None

def drive_wait():
    state = {"locked": False}
    g = wait(state)
    next(g)
    state["locked"] = True
    log.append("send %r" % (g.send(None),))
    state["locked"] = False
    try:
        log.append("throw %r" % (g.throw(Stop("foo")),))
    except Stop as e:
        log.append("throw raised %r" % (e,))
    return state["locked"]

class NS(dict):
    def __delitem__(self, k):
        if k == "e":
            raise KeyError("no del")
        super().__delitem__(k)

class Meta(type):
    @classmethod
    def __prepare__(mcls, name, bases):
        return NS()

def handler_completion():
    class C(metaclass=Meta):
        try:
            raise ValueError("v")
        except ValueError as e:
            pass
    return C

for f in (ret_finally, break_finally, continue_finally, ret_with, break_with,
          continue_with, ret_async_with, ret_in_handler,
          ret_from_handler_outer_finally, ret_nested, ret_inner_except,
          ret_exceptional_finally, ret_star_body, loop_in_finally, drive_wait,
          handler_completion):
    show(f)
`)
}
