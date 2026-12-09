"""CPython compile() oracle for internal/compiler tests.

Reads JSON-line requests {"source": hex, "filename": str, "mode": str,
"flags": int, "optimize": int} and writes one JSON line per request. A success
is {"codes": [code, ...]} with nested code objects in co_consts order; a
failure is {"error": {...}}. SyntaxWarnings are recorded in "warnings".
"""

import json
import sys
import warnings

CO_FAST_ARG_POS = 0x02
CO_FAST_ARG_KW = 0x04
CO_FAST_ARG_VAR = 0x08
CO_FAST_HIDDEN = 0x10
CO_FAST_LOCAL = 0x20
CO_FAST_CELL = 0x40
CO_FAST_FREE = 0x80


# marshal.loads cannot construct code objects on some hardened builds, and in
# any case we only need their metadata. This small reader implements the part
# of marshal format version 5 needed to reach co_localsplusnames/kinds.
class MReader:
    def __init__(self, data):
        self.d = data
        self.i = 0
        self.refs = []

    def byte(self):
        x = self.d[self.i]
        self.i += 1
        return x

    def long(self):
        x = int.from_bytes(self.d[self.i:self.i+4], "little", signed=True)
        self.i += 4
        return x

    def bytes_(self, n):
        x = self.d[self.i:self.i+n]
        self.i += n
        return x

    def obj(self):
        raw = self.byte()
        flag = raw & 0x80
        t = chr(raw & 0x7f)
        composite = t in "([{<>:c"
        idx = None
        if flag:
            idx = len(self.refs)
            self.refs.append(None)
        if t == "0" or t == "?": v = None
        elif t == "N": v = None
        elif t == "F": v = False
        elif t == "T": v = True
        elif t == "S": v = StopIteration
        elif t == ".": v = ...
        elif t == "i": v = self.long()
        elif t == "I": v = int.from_bytes(self.bytes_(8), "little", signed=True)
        elif t == "g":
            import struct
            v = struct.unpack("<d", self.bytes_(8))[0]
        elif t == "y":
            import struct
            v = complex(*struct.unpack("<dd", self.bytes_(16)))
        elif t == "l":
            n = self.long()
            sign = -1 if n < 0 else 1
            n = abs(n)
            v = 0
            for j in range(n):
                digit = int.from_bytes(self.bytes_(2), "little")
                v |= digit << (15 * j)
            v *= sign
        elif t in "suatA":
            n = self.long()
            b = self.bytes_(n)
            v = b if t == "s" else b.decode("utf-8", "surrogatepass")
        elif t in "zZ":
            n = self.byte()
            v = self.bytes_(n).decode("ascii")
        elif t == ")":
            v = tuple(self.obj() for _ in range(self.byte()))
        elif t == "(":
            v = tuple(self.obj() for _ in range(self.long()))
        elif t == "[":
            v = [self.obj() for _ in range(self.long())]
        elif t == "{":
            v = {}
            while True:
                save = self.i
                if self.d[self.i] == ord("0"):
                    self.i += 1
                    break
                k = self.obj()
                v[k] = self.obj()
        elif t in "<>":
            v = set(self.obj() for _ in range(self.long()))
            if t == ">": v = frozenset(v)
        elif t == "r":
            v = self.refs[self.long()]
        elif t == ":":
            v = (self.obj(), self.obj(), self.obj())
        elif t == "c":
            argcount = self.long(); posonly = self.long(); kwonly = self.long()
            stacksize = self.long(); flags = self.long()
            bytecode = self.obj(); consts = self.obj(); names = self.obj()
            lpnames = self.obj(); lpkinds = self.obj(); filename = self.obj()
            name = self.obj(); qualname = self.obj(); firstlineno = self.long()
            linetable = self.obj(); exceptiontable = self.obj()
            v = {"_code": True, "argcount": argcount, "posonlyargcount": posonly,
                 "kwonlyargcount": kwonly, "flags": flags, "consts": consts,
                 "localsplusnames": lpnames, "localspluskinds": lpkinds,
                 "name": name, "qualname": qualname,
                 "exceptiontable": exceptiontable}
        else:
            raise ValueError("unsupported marshal type %r at %d" % (t, self.i))
        if flag:
            self.refs[idx] = v
        return v


def marshalled_metadata(co):
    try:
        import marshal
        return MReader(marshal.dumps(co)).obj()
    except Exception:
        return None


def localsplus(co):
    # CPython exposes the three logical slices but not the implementation's
    # localsplus kinds. Reconstruct the layout and the kinds visible through
    # those slices; hiddenness is represented separately only when inferable.
    names = list(co.co_varnames)
    kinds = [CO_FAST_LOCAL] * len(names)
    args = co.co_argcount + co.co_posonlyargcount + co.co_kwonlyargcount
    flags = co.co_flags
    if flags & 4:
        args += 1
    if flags & 8:
        args += 1
    pos = 0
    for count, kind in (
        (co.co_posonlyargcount, CO_FAST_ARG_POS),
        (co.co_argcount - co.co_posonlyargcount, CO_FAST_ARG_POS | CO_FAST_ARG_KW),
        (co.co_kwonlyargcount, CO_FAST_ARG_KW),
    ):
        for i in range(pos, min(pos + count, len(kinds))):
            kinds[i] |= kind
        pos += count
    if flags & 4 and pos < len(kinds):
        kinds[pos] |= CO_FAST_ARG_VAR | CO_FAST_ARG_POS
        pos += 1
    if flags & 8 and pos < len(kinds):
        kinds[pos] |= CO_FAST_ARG_VAR | CO_FAST_ARG_KW
        pos += 1
    for name in co.co_cellvars:
        if name in names:
            kinds[names.index(name)] |= CO_FAST_CELL
        else:
            names.append(name)
            kinds.append(CO_FAST_CELL)
    for name in co.co_freevars:
        names.append(name)
        kinds.append(CO_FAST_FREE)
    md = marshalled_metadata(co)
    if md is not None:
        return list(md["localsplusnames"]), list(md["localspluskinds"])
    return names, kinds


def read_varint(data, i):
    value = 0
    while True:
        b = data[i]
        i += 1
        value = (value << 6) | (b & 63)
        if not b & 64:
            return value, i


def exception_entries(data):
    entries = []
    i = 0
    while i < len(data):
        start, i = read_varint(data, i)
        size, i = read_varint(data, i)
        target, i = read_varint(data, i)
        depth_lasti, i = read_varint(data, i)
        entries.append({
            "start": start,
            "end": start + size,
            "target": target,
            "depth": depth_lasti >> 1,
            "lasti": depth_lasti & 1,
        })
    return entries


def handler_shape(co):
    # Compare logical handlers, not byte ranges: orochi's register bytecode
    # owns nested intervals differently from CPython's stack bytecode. Entries
    # for the same target are segments of one logical handler; the sorted
    # lasti flags of distinct targets are the portable shape.
    md = marshalled_metadata(co)
    if md is None:
        return []
    logical = {}
    for e in exception_entries(md["exceptiontable"]):
        logical[(e["target"], e["lasti"])] = e["lasti"]
    return sorted(logical.values())


def code_info(co):
    varnames, kinds = localsplus(co)
    lines = sorted({x[2] for x in co.co_lines() if x[2] is not None})
    nested = [code_info(x) for x in co.co_consts if isinstance(x, type(co))]
    doc = co.co_consts[0] if co.co_flags & 0x4000000 and co.co_consts else None
    return {
        "name": co.co_name,
        "qualname": co.co_qualname,
        "firstlineno": co.co_firstlineno,
        "argcount": co.co_argcount,
        "posonlyargcount": co.co_posonlyargcount,
        "kwonlyargcount": co.co_kwonlyargcount,
        "flags": co.co_flags,
        "varnames": list(co.co_varnames),
        "cellvars": list(co.co_cellvars),
        "freevars": list(co.co_freevars),
        "localsplusnames": varnames,
        "localspluskinds": kinds,
        "names": list(co.co_names),
        "docstring": doc,
        "lines": lines,
        "handlershape": handler_shape(co),
        "nested": nested,
    }


def error_info(e):
    d = {"type": type(e).__name__, "msg": str(e)}
    if isinstance(e, SyntaxError):
        for name in ("msg", "lineno", "offset", "end_lineno", "end_offset"):
            d[name] = getattr(e, name, None)
    return d


def warning_info(w):
    return {
        "category": w.category.__name__,
        "message": str(w.message),
        "filename": w.filename,
        "lineno": w.lineno,
    }


def main():
    for line in sys.stdin:
        req = json.loads(line)
        src = bytes.fromhex(req["source"])
        optimize = req.get("optimize", 0)
        try:
            with warnings.catch_warnings(record=True) as ws:
                warnings.simplefilter("always")
                try:
                    co = compile(src, req.get("filename", "<unknown>"), req.get("mode", "exec"),
                                 req.get("flags", 0), dont_inherit=True, optimize=optimize)
                except Exception as e:
                    out = {"error": error_info(e), "warnings": [warning_info(w) for w in ws]}
                else:
                    out = {"codes": [code_info(co)], "warnings": [warning_info(w) for w in ws]}
        except Exception as e:
            out = {"error": error_info(e), "warnings": []}
        sys.stdout.write(json.dumps(out) + "\n")
        sys.stdout.flush()


if __name__ == "__main__":
    main()
