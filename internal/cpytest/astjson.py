"""Writes trees of CPython's ast module as JSON for ast.FromJSON (internal/ast/json.go).

As a script it reads requests as JSON lines on standard input, each
{"source": hex, "filename": str, "mode": str, "flags": int, "feature_version": [3, n] or null,
"dump": bool}, and writes one JSON line for each: {"tree": ..., "dump": str} (the dump,
ast.dump(tree, include_attributes=True), when the request asks for it) or {"error": {...}},
where the error holds the exception's type and its SyntaxError fields.
"""

import ast
import json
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
        # ASDL's constant fields (Constant.value, MatchSingleton.value,
        # Interpolation.str) are the fields of type object.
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
    return d


def main():
    for line in sys.stdin:
        req = json.loads(line)
        src = bytes.fromhex(req["source"])
        fv = req.get("feature_version")
        try:
            tree = compile(src, req.get("filename", "<unknown>"), req.get("mode", "exec"),
                           req.get("flags", 0) | ast.PyCF_ONLY_AST, dont_inherit=True,
                           _feature_version=-1 if fv is None else fv[1])
            out = {"tree": node(tree)}
            if req.get("dump"):
                out["dump"] = ast.dump(tree, include_attributes=True)
        except Exception as e:
            out = {"error": error(e)}
        sys.stdout.write(json.dumps(out) + "\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()
