package vm

import "testing"

// TestNewFunctionGlobals compares __module__ and __builtins__ of functions made in dicts
// of globals of all shapes, one after the other: each new function looks where the one
// before found the two names.
func TestNewFunctionGlobals(t *testing.T) {
	checkSameAsCPython(t, `
import builtins, types
src = "def f(): return len\nr = (f.__module__, type(f.__builtins__).__name__, sorted(f.__builtins__)[:2] if len(f.__builtins__) < 5 else len(f.__builtins__) > 100, f.__globals__ is globals())"
code = compile(src, "x", "exec")
own = {"len": 7, "type": type, "sorted": sorted, "globals": globals}
mod = types.ModuleType("bmod"); mod.__dict__.update({k: getattr(builtins, k) for k in ("len", "type", "sorted", "globals")})
class D(dict): pass
def fill(n): return {"k%d" % i: i for i in range(n)}
made = [
    {"__name__": "a"}, {"__builtins__": builtins, "__name__": "b"}, {"x": 1, "__name__": "c", "__builtins__": vars(builtins)},
    {**fill(3), "__builtins__": mod}, {}, {"__name__": None}, {"__name__": 5, 3: 4}, {3: 4, "__name__": "g"},
    {**fill(40), "__name__": "h", "__builtins__": vars(builtins)}, {**fill(300), "__name__": "i"}, D(__name__="j"),
    {"__builtins__": vars(builtins), "y": 2, "__name__": "k"}]
gone = {"__name__": "l", "__builtins__": vars(builtins), "z": 1}; del gone["__name__"]; made.append(gone)
back = dict(gone); back["__name__"] = "m"; made.append(back)
for turn in range(2):
    for d in made + made[::-1]:
        exec(code, d)
        print(d["r"], end=" ")
    print()
fs = []
for n in ("p", "q"):
    __name__ = n
    fs.append(lambda: 0)
del __name__
fs.append(lambda: 0)
__name__ = "back"
fs.append(lambda: 0)
print([f.__module__ for f in fs])
def g(): return lambda: len
saved = globals().pop("__builtins__", None)
a = g()
globals()["__builtins__"] = {"len": 1}
b = g()
globals()["__builtins__"] = saved
c = g()
print(a.__builtins__ is c.__builtins__, b.__builtins__, a(), b(), c())
`)
}
