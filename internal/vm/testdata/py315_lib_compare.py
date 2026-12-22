"""Canonicalize the language surface of every .py file under a CPython Lib.

Usage: py315_lib_compare.py ROOT [parts] [--full] [--only=SUBSTRING]

parts is a comma-separated subset of compile,ast,symtable (default: all).
One JSON object is written for each file, in path order. ASTs and symbol
tables are walked generically, without ast.dump or the symtable module's
version-specific presentation. By default the canonical walks are hashed;
--full includes them in full for diagnosis.
"""

import ast
import hashlib
import json
import os
import sys
import warnings
import _symtable


def freeze(value):
    if isinstance(value, ast.AST):
        return [
            type(value).__name__,
            [[name, freeze(getattr(value, name))] for name in value._fields],
            [[name, freeze(getattr(value, name))] for name in value._attributes],
        ]
    if isinstance(value, (list, tuple)):
        return ["seq", type(value).__name__, [freeze(x) for x in value]]
    if value is None:
        return ["none"]
    if value is Ellipsis:
        return ["ellipsis"]
    if isinstance(value, bool):
        return ["bool", value]
    if isinstance(value, int):
        return ["int", str(value)]
    if isinstance(value, float):
        return ["float", value.hex()]
    if isinstance(value, complex):
        return ["complex", value.real.hex(), value.imag.hex()]
    if isinstance(value, str):
        return ["str", value]
    if isinstance(value, bytes):
        return ["bytes", value.hex()]
    return ["object", type(value).__name__, repr(value)]


def canonical_json(value):
    return json.dumps(value, ensure_ascii=True, sort_keys=True, separators=(",", ":"))


def walked(value, full):
    frozen = freeze(value)
    data = canonical_json(frozen)
    if full:
        return {"tree": frozen}
    return {"sha256": hashlib.sha256(data.encode("ascii")).hexdigest(), "length": len(data)}


def exception_info(exc):
    return {
        "type": type(exc).__name__,
        "message": getattr(exc, "msg", str(exc)),
        "lineno": getattr(exc, "lineno", None),
        "offset": getattr(exc, "offset", None),
        "end_lineno": getattr(exc, "end_lineno", None),
        "end_offset": getattr(exc, "end_offset", None),
    }


def compile_result(source, path):
    try:
        compile(source, path, "exec")
    except BaseException as exc:
        return {"ok": False, "error": exception_info(exc)}
    return {"ok": True}


def ast_result(source, path, full):
    try:
        tree = ast.parse(source, path, "exec")
    except BaseException as exc:
        return {"ok": False, "error": exception_info(exc)}
    try:
        result = {"ok": True}
        result.update(walked(tree, full))
        return result
    except BaseException as exc:
        return {"ok": False, "walker_error": exception_info(exc)}


def walk_symtable_entry(entry):
    symbols = [[name, entry.symbols[name]] for name in sorted(entry.symbols)]
    return [
        entry.type,
        entry.name,
        entry.lineno,
        entry.nested,
        freeze(entry.varnames),
        symbols,
        [walk_symtable_entry(child) for child in entry.children],
    ]


def symtable_result(source, path, full):
    try:
        table = _symtable.symtable(source, path, "exec")
    except BaseException as exc:
        return {"ok": False, "error": exception_info(exc)}
    try:
        frozen = walk_symtable_entry(table)
        data = canonical_json(frozen)
        if full:
            return {"ok": True, "tree": frozen}
        return {
            "ok": True,
            "sha256": hashlib.sha256(data.encode("ascii")).hexdigest(),
            "length": len(data),
        }
    except BaseException as exc:
        return {"ok": False, "walker_error": exception_info(exc)}


def main(argv):
    root = argv[1]
    parts = {"compile", "ast", "symtable"}
    full = False
    only = None
    for arg in argv[2:]:
        if arg == "--full":
            full = True
        elif arg.startswith("--only="):
            only = arg[len("--only="):]
        elif arg:
            parts = set(arg.split(","))

    paths = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames.sort()
        for filename in sorted(filenames):
            if filename.endswith(".py"):
                paths.append(os.path.join(dirpath, filename))
    paths.sort()

    warnings.simplefilter("ignore")
    for path in paths:
        rel = os.path.relpath(path, root).replace(os.sep, "/")
        if only is not None and only not in rel:
            continue
        with open(path, "rb") as f:
            source = f.read()
        row = {"file": rel}
        if "compile" in parts:
            row["compile"] = compile_result(source, path)
        if "ast" in parts:
            row["ast"] = ast_result(source, path, full)
        if "symtable" in parts:
            row["symtable"] = symtable_result(source, path, full)
        sys.stdout.write(canonical_json(row) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
