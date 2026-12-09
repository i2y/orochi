# Oracle for orochi's internal/symtable differential tests.
#
# Reads JSON lines {"id": int, "source": hex, "filename": str, "mode": str}
# and writes one JSON line for each with CPython's AST (in the format of
# internal/cpytest/astjson.py), symtable, compile flags and errors.

import ast
import json
import symtable
import sys


def constant(v):
    if v is None:
        return {"_const": "None"}
    if v is ...:
        return {"_const": "Ellipsis"}
    if isinstance(v, bool):
        return {"_const": "bool", "v": v}
    if isinstance(v, int):
        return {"_const": "int", "v": str(v)}
    if isinstance(v, float):
        return {"_const": "float", "v": v.hex()}
    if isinstance(v, complex):
        return {"_const": "complex", "re": v.real.hex(), "im": v.imag.hex()}
    if isinstance(v, str):
        return {"_const": "str", "v": v.encode("utf-8", "surrogatepass").hex()}
    if isinstance(v, bytes):
        return {"_const": "bytes", "v": v.hex()}
    if isinstance(v, tuple):
        return {"_const": "tuple", "v": [constant(x) for x in v]}
    if isinstance(v, frozenset):
        return {"_const": "frozenset", "v": [constant(x) for x in v]}
    raise TypeError("unexpected constant %r" % (v,))


def node(n):
    if n is None:
        return None
    if isinstance(n, list):
        return [node(x) for x in n]
    if not isinstance(n, ast.AST):
        return n
    d = {"_type": type(n).__name__}
    types = type(n)._field_types
    for name in n._fields:
        v = getattr(n, name, None)
        if types.get(name) is object:
            d[name] = constant(v)
        else:
            d[name] = node(v)
    for name in n._attributes:
        d[name] = getattr(n, name, None)
    return d


def error(e):
    d = {"type": type(e).__name__, "args": [str(a) for a in e.args[:1]]}
    if isinstance(e, SyntaxError):
        for name in ("msg", "filename", "lineno", "offset", "text", "end_lineno", "end_offset"):
            d[name] = getattr(e, name, None)
    else:
        d["msg"] = str(e)
    return d


def entry(e):
    return {
        "type": e.type,
        "name": e.name,
        "lineno": e.lineno,
        "nested": e.nested,
        "symbols": [{"name": k, "flags": v} for k, v in e.symbols.items()],
        "varnames": list(e.varnames),
        "children": [entry(c) for c in e.children],
    }


CO_FUTURE_DIVISION = 0x20000
CO_FUTURE_ABSOLUTE_IMPORT = 0x40000
CO_FUTURE_WITH_STATEMENT = 0x80000
CO_FUTURE_PRINT_FUNCTION = 0x100000
CO_FUTURE_UNICODE_LITERALS = 0x200000
CO_FUTURE_BARRY_AS_BDFL = 0x400000
CO_FUTURE_GENERATOR_STOP = 0x800000
CO_FUTURE_ANNOTATIONS = 0x1000000
PYCF_MASK = (CO_FUTURE_DIVISION | CO_FUTURE_ABSOLUTE_IMPORT |
             CO_FUTURE_WITH_STATEMENT | CO_FUTURE_PRINT_FUNCTION |
             CO_FUTURE_UNICODE_LITERALS | CO_FUTURE_BARRY_AS_BDFL |
             CO_FUTURE_GENERATOR_STOP | CO_FUTURE_ANNOTATIONS)


def answer(req):
    src = bytes.fromhex(req["source"])
    filename = req.get("filename", "<unknown>")
    mode = req.get("mode", "exec")
    out = {"id": req.get("id", 0)}
    try:
        tree = compile(src, filename, mode, ast.PyCF_ONLY_AST, dont_inherit=True)
        out["tree"] = node(tree)
    except Exception as e:
        out["parse_error"] = error(e)
        return out
    try:
        tab = symtable.symtable(src, filename, mode)
        out["symtable"] = entry(tab._table)
    except Exception as e:
        out["error"] = error(e)
    try:
        code = compile(src, filename, mode, dont_inherit=True)
        out["compile_flags"] = code.co_flags
        out["future_flags"] = code.co_flags & PYCF_MASK
    except Exception as e:
        out["compile_error"] = error(e)
    return out


def main():
    for line in sys.stdin:
        req = json.loads(line)
        sys.stdout.write(json.dumps(answer(req), ensure_ascii=True) + "\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()
