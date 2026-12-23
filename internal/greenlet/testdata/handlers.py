# Switches inside handlers that only compare the class of what they handle: each
# greenlet has the exception it handles, with its traceback, for itself.
import gc
import sys
from greenlet import GreenletExit, greenlet, getcurrent

main = getcurrent()


def lines(exc):
    """The exceptions of a chain, each with the function and the line of its traceback."""
    out = []
    while exc is not None:
        entries, tb = [], exc.__traceback__
        while tb is not None:
            code = tb.tb_frame.f_code
            entries.append((code.co_name, tb.tb_lineno - code.co_firstlineno))
            tb = tb.tb_next
        out.append((type(exc).__name__, entries))
        exc = exc.__context__
    return out


def worker(n):
    for i in range(n):
        try:
            {}[i]
        except KeyError:
            main.switch(i)
        try:
            [][i]
        except IndexError:
            main.switch(lines(sys.exception()))
        main.switch(lines(sys.exception()))
    return "done"


def raises_again():
    try:
        {}["a"]
    except KeyError:
        g = greenlet(worker)
        print(g.switch(2), lines(sys.exception()))
        while not g.dead:
            print(g.switch())
        raise


def raises_new():
    try:
        {}["a"]
    except KeyError:
        g = greenlet(worker)
        g.switch(3)
        try:
            [].pop()
        except IndexError:
            print(g.switch())
            {}["b"]


def throws():
    try:
        {}["a"]
    except KeyError:
        g = greenlet(worker)
        g.switch(3)
        try:
            g.throw(ValueError)
        except ValueError:
            print(lines(sys.exception()))
        raise


def drops():
    g = greenlet(worker)
    g.switch(3)
    try:
        {}["a"]
    except KeyError:
        del g
        gc.collect()
        raise


def drops_two():
    gs = [greenlet(worker), greenlet(worker)]
    for g in gs:
        g.switch(3)
    del g
    try:
        {}["a"]
    except KeyError:
        try:
            {}["b"]
        except KeyError:
            gs.clear()
            gc.collect()
        print(lines(sys.exception()))
        raise


kept = []


def refuses():
    while True:
        try:
            main.switch()
        except GreenletExit:
            kept.append(getcurrent())


def drops_again():
    g = greenlet(refuses)
    g.switch()
    del g
    gc.collect()
    stderr = sys.stderr
    del sys.stderr  # greenlet would say there that it did not end
    try:
        {}["a"]
    except KeyError:
        kept.clear()
        gc.collect()
        raise
    finally:
        sys.stderr = stderr


def in_generator():
    def gen():
        try:
            {}["g"]
        except KeyError:
            main.switch("from a generator")
        yield 1
        try:
            {}["h"]
        except KeyError:
            main.switch("again")
            raise
    return list(gen())


def started_in_generator():
    g = greenlet(in_generator)
    try:
        {}["a"]
    except KeyError:
        print(g.switch())
        print(g.switch(), lines(sys.exception()))
        g.switch()


for f in (raises_again, raises_new, throws, drops, drops_two, drops_again, started_in_generator):
    for i in range(3):
        try:
            f()
        except LookupError as e:
            print(f.__name__, lines(e), lines(sys.exception()) == lines(e))
        print(sys.exception())
