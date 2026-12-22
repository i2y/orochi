#!/usr/bin/env python3
"""Translate CPython 3.15.3's CJK codec mapping tables to Go.

This script parses the generated headers of Modules/cjkcodecs
(mappings_jp.h, mappings_jisx0213_pair.h, mappings_kr.h, mappings_cn.h,
mappings_tw.h and mappings_hk.h, which CPython's Tools/unicode/genmap_*.py
make from the Unicode Consortium's and the vendors' mapping files) and writes
internal/vm/zcjk_<header>.go for each. It does not use Python's own codecs.
Run it from the repository root as:

    python3 -I tools/cjkgen/cjkgen.py [directory]

which writes the Go files into directory (internal/vm by default).

The Go tables keep the C names. A C header holds the maps of a table in one
array (__jisx0208_decmap) that the 256 entries of its index
(jisx0208_decmap, of struct dbcs_index, struct unim_index or struct
widedbcs_index) point into, each entry at the row of its first byte; in Go
each entry's map is a slice of its own row (the elements from the pointer on,
top - bottom + 1 of them), so that the tables are static data of the Go
binary (a Go slice of another array is made when the program starts). The
arrays of the rows themselves (the names with two underscores) are not
written: nothing but the indexes refers to them. The macros U, N, M and D
of cjkcodecs.h that the tables use are written as the constants they
abbreviate (UNIINV, NOCHAR, MULTIC and DBCINV, which cjkcodecs.go defines).

The alg_jisx0201.h and emu_jisx0213_2000.h headers of Modules/cjkcodecs are
macros, not tables: cjkcodecs.go translates them.
"""

from __future__ import annotations

import re
import sys
import textwrap
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SRC = ROOT / "third_party" / "cpython-src"
CJK = "Modules/cjkcodecs"
OUT = ROOT / "internal" / "vm"
CPYTHON = "3.15.3"

HEADERS = [
    "mappings_jp.h",
    "mappings_jisx0213_pair.h",
    "mappings_kr.h",
    "mappings_cn.h",
    "mappings_tw.h",
    "mappings_hk.h",
]

# The element type of each C type of a map, in Go (cjkcodecs.go defines
# ucs2_t and DBCHAR; Py_UCS4 is rune).
ELEMENT_TYPES = {
    "ucs2_t": "ucs2_t",
    "DBCHAR": "DBCHAR",
    "Py_UCS4": "rune",
    "unsigned char": "byte",
}

# The index structs, and the C type of the maps their entries point to.
INDEX_TYPES = {
    "dbcs_index": "ucs2_t",
    "widedbcs_index": "Py_UCS4",
    "unim_index": "DBCHAR",
}

# The shorter macros of cjkcodecs.h that the tables use.
MACROS = {"U": "UNIINV", "N": "NOCHAR", "M": "MULTIC", "D": "DBCINV"}

WIDTH = 79  # the width of the lines of values, as the C headers' (with a tab)


def fail(message: str) -> None:
    raise SystemExit("cjkgen: " + message)


def read_header(name: str) -> str:
    path = SRC / CJK / name
    try:
        return path.read_text(encoding="utf-8")
    except FileNotFoundError:
        fail(f"{path} is missing; run tools/fetch-cpython.sh")
    return ""


def strip_comments(text: str) -> str:
    # The generated headers have no string literals.
    text = re.sub(r"/\*.*?\*/", "", text, flags=re.S)
    return re.sub(r"//[^\n]*", "", text)


def resolve_conditionals(text: str) -> str:
    """Keeps the #else branch of #ifdef EXTERN_JISX0213_PAIR (the tables of
    _codecs_jp; _codecs_iso2022, which defines EXTERN_JISX0213_PAIR, imports
    them with importmap) and the lines outside conditionals."""
    out = []
    state = None  # None outside a conditional, "if" or "else" inside
    for line in text.split("\n"):
        s = line.strip()
        if s.startswith("#ifdef"):
            if state is not None or s != "#ifdef EXTERN_JISX0213_PAIR":
                fail(f"unexpected conditional: {s}")
            state = "if"
            continue
        if s == "#else":
            if state != "if":
                fail("#else outside #ifdef")
            state = "else"
            continue
        if s == "#endif":
            if state is None:
                fail("#endif outside #ifdef")
            state = None
            continue
        if state == "if":
            continue
        out.append(line)
    if state is not None:
        fail("unterminated #ifdef")
    return "\n".join(out)


def matching_brace(text: str, opening: int) -> int:
    depth = 0
    for i in range(opening, len(text)):
        c = text[i]
        if c == "{":
            depth += 1
        elif c == "}":
            depth -= 1
            if depth == 0:
                return i
    fail("unbalanced braces")
    return -1


def parse_int(token: str) -> int:
    try:
        return int(token, 0)
    except ValueError:
        fail(f"bad number {token!r}")
    return 0


def parse_value(token: str):
    """A value of a map: an int, or the name of a macro of cjkcodecs.h."""
    if token in MACROS:
        return token
    return parse_int(token)


DECL_RE = re.compile(
    r"static\s+const\s+(?P<type>unsigned\s+char|ucs2_t|DBCHAR|Py_UCS4|struct\s+\w+)\s+"
    r"(?P<name>\w+)\s*\[(?P<size>[^\]]*)\]\s*=\s*\{"
)
RANGES_RE = re.compile(
    r"static\s+const\s+struct\s+(?P<struct>_gb18030_to_unibmp_ranges)\s*\{(?P<fields>[^}]*)\}\s*"
    r"(?P<name>\w+)\s*\[\s*\]\s*=\s*\{"
)
DEFINE_RE = re.compile(r"^#define\s+(\w+)\s+(\S+)\s*$", re.M)


class Header:
    def __init__(self, name: str):
        self.name = name
        text = resolve_conditionals(strip_comments(read_header(name)))
        self.defines = [(m.group(1), parse_int(m.group(2))) for m in DEFINE_RE.finditer(text)]
        consts = dict(self.defines)
        text = DEFINE_RE.sub("", text)
        self.decls = []  # (kind, name, ctype, size, body) in the header's order
        spans = []  # where the declarations are, ';' included
        pos = 0
        while True:
            m = DECL_RE.search(text, pos)
            r = RANGES_RE.search(text, pos)
            if m is None and r is None:
                break
            if r is not None and (m is None or r.start() < m.start()):
                m = r
                end = matching_brace(text, m.end() - 1)
                body = text[m.end() : end]
                self.decls.append(("ranges", m.group("name"), m.group("struct"), None, body))
            else:
                end = matching_brace(text, m.end() - 1)
                body = text[m.end() : end]
                size = m.group("size").strip()
                if size == "":
                    n = None
                elif size in consts:
                    n = (size, consts[size])
                else:
                    n = (None, parse_int(size))
                ctype = re.sub(r"\s+", " ", m.group("type"))
                self.decls.append(("array", m.group("name"), ctype, n, body))
            semicolon = re.match(r"\s*;", text[end + 1 :])
            if not semicolon:
                fail(f"{name}: no ';' after the initializer of {self.decls[-1][1]}")
            spans.append((m.start(), end + 1 + semicolon.end()))
            pos = end + 1
        rest = []
        prev = 0
        for start, stop in spans:
            rest.append(text[prev:start])
            prev = stop
        rest.append(text[prev:])
        leftover = "".join(rest).strip()
        if leftover:
            fail(f"{name}: unparsed text: {leftover[:200]!r}")


def scalars(body: str) -> list:
    tokens = [t for t in re.split(r"[\s,]+", body) if t]
    return [parse_value(t) for t in tokens]


ENTRY_RE = re.compile(r"\{\s*(?:0|(?P<base>__\w+)\s*\+\s*(?P<off>\d+))\s*,\s*(?P<bottom>\d+)\s*,\s*(?P<top>\d+)\s*\}")


def index_entries(body: str, decl: str) -> list:
    entries = []
    pos = 0
    for m in ENTRY_RE.finditer(body):
        if body[pos : m.start()].strip(" \t\n,"):
            fail(f"{decl}: unparsed index text {body[pos:m.start()]!r}")
        pos = m.end()
        base = m.group("base")
        bottom, top = int(m.group("bottom")), int(m.group("top"))
        if base is None:
            if bottom != 0 or top != 0:
                fail(f"{decl}: a NULL map with a range")
            entries.append(None)
        else:
            entries.append((base, int(m.group("off")), bottom, top))
    if body[pos:].strip(" \t\n,"):
        fail(f"{decl}: unparsed index text {body[pos:]!r}")
    return entries


def tuples(body: str, width: int, decl: str) -> list:
    rows = []
    pos = 0
    for m in re.finditer(r"\{([^{}]*)\}", body):
        if body[pos : m.start()].strip(" \t\n,"):
            fail(f"{decl}: unparsed text {body[pos:m.start()]!r}")
        pos = m.end()
        values = [parse_int(t) for t in re.split(r"[\s,]+", m.group(1)) if t]
        if len(values) != width:
            fail(f"{decl}: a row of {len(values)} values")
        rows.append(values)
    if body[pos:].strip(" \t\n,"):
        fail(f"{decl}: unparsed text {body[pos:]!r}")
    return rows


def go_value(v, hexadecimal: bool = False) -> str:
    if isinstance(v, str):
        return MACROS[v]
    if hexadecimal:
        return f"0x{v:04x}"
    return str(v)


def wrap(values: list[str], indent: str) -> list[str]:
    """Lines of the comma-separated values, each at most WIDTH columns wide
    (a tab counting as eight)."""
    lines = []
    line = ""
    width = 8 * len(indent)
    for v in values:
        item = v + ","
        if line and width + len(line) + 1 + len(item) > WIDTH:
            lines.append(indent + line)
            line = item
        else:
            line = item if not line else line + " " + item
    if line:
        lines.append(indent + line)
    return lines


def doc(text: str) -> str:
    """The comment lines of text, at most WIDTH columns wide."""
    lines = textwrap.wrap(text, WIDTH - 3, break_long_words=False, break_on_hyphens=False)
    return "".join("// " + line + "\n" for line in lines)


def check_range(name: str, v, ctype: str) -> None:
    if isinstance(v, str):
        return
    limit = {"ucs2_t": 0xFFFF, "DBCHAR": 0xFFFF, "Py_UCS4": 0x7FFFFFFF, "unsigned char": 0xFF}[ctype]
    if not 0 <= v <= limit:
        fail(f"{name}: value {v} out of range for {ctype}")


def write_header(h: Header, outdir: Path) -> str:
    stem = h.name[: -len(".h")].removeprefix("mappings_")
    path = outdir / f"zcjk_{stem}.go"
    arrays = {}  # the arrays of rows: name -> (ctype, values)
    out = []
    out.append(f"// Code generated by tools/cjkgen from {CJK}/{h.name} of CPython {CPYTHON}. DO NOT EDIT.\n\n")
    out.append("package vm\n\n")
    for name, value in h.defines:
        out.append(doc(f"{name} is #define {name} {value} of {h.name}."))
        out.append(f"const {name} = {value}\n\n")

    for kind, name, ctype, size, body in h.decls:
        if kind == "array" and ctype in ELEMENT_TYPES and name.startswith("__"):
            values = scalars(body)
            if size is None or size[1] != len(values):
                fail(f"{h.name}: {name} has {len(values)} values, not {size}")
            for v in values:
                check_range(name, v, ctype)
            arrays[name] = (ctype, values, [False] * len(values))

    for kind, name, ctype, size, body in h.decls:
        if kind == "ranges":
            rows = tuples(body, 3, name)
            out.append(doc(f"_gb18030_to_unibmp_ranges is struct _gb18030_to_unibmp_ranges of {h.name}."))
            out.append(
                "type _gb18030_to_unibmp_ranges struct {\n"
                "\tfirst, last rune // Py_UCS4\n"
                "\tbase        DBCHAR\n"
                "}\n\n"
            )
            out.append(doc(f"{name} is static const struct _gb18030_to_unibmp_ranges {name}[] of {h.name}."))
            out.append(f"var {name} = [...]_gb18030_to_unibmp_ranges{{\n")
            for first, last, base in rows:
                out.append(f"\t{{{first}, {last}, {base}}},\n")
            out.append("}\n\n")
            continue
        if ctype in ELEMENT_TYPES:
            if name.startswith("__"):
                continue
            # A plain array that the codecs use directly (big5hkscs_phint_*).
            values = scalars(body)
            if size is not None and size[1] != len(values):
                fail(f"{h.name}: {name} has {len(values)} values, not {size}")
            for v in values:
                check_range(name, v, ctype)
            dim = "..." if size is None else (size[0] or str(size[1]))
            cdim = "" if size is None else (size[0] or str(size[1]))
            out.append(doc(f"{name} is static const {ctype} {name}[{cdim}] of {h.name}."))
            out.append(f"var {name} = [{dim}]{ELEMENT_TYPES[ctype]}{{\n")
            out.extend(line + "\n" for line in wrap([go_value(v) for v in values], "\t"))
            out.append("}\n\n")
            continue
        struct = ctype.removeprefix("struct ")
        if struct == "pair_encodemap":
            rows = tuples(body, 2, name)
            if size is None or size[1] != len(rows):
                fail(f"{h.name}: {name} has {len(rows)} rows, not {size}")
            dim = size[0] or str(size[1])
            out.append(doc(f"{name} is static const struct pair_encodemap {name}[{dim}] of {h.name}."))
            out.append(f"var {name} = [{dim}]pair_encodemap{{\n")
            for uniseq, code in rows:
                out.append(f"\t{{0x{uniseq:08x}, 0x{code:04x}}},\n")
            out.append("}\n\n")
            continue
        if struct not in INDEX_TYPES:
            fail(f"{h.name}: unexpected struct {struct} of {name}")
        entries = index_entries(body, name)
        if size is None or size[1] != 256 or len(entries) != 256:
            fail(f"{h.name}: {name} has {len(entries)} entries, not 256")
        elem = INDEX_TYPES[struct]
        bases = {e[0] for e in entries if e is not None}
        if len(bases) > 1:
            fail(f"{h.name}: {name} points into {sorted(bases)}")
        base = bases.pop() if bases else None
        if base is not None:
            if base not in arrays:
                fail(f"{h.name}: {name} points into {base}, which is not defined before it")
            if arrays[base][0] != elem:
                fail(f"{h.name}: {name} ({struct}) points into {base} of {arrays[base][0]}")
        rows = f"; the map of each entry is its row of {base}[{len(arrays[base][1])}]" if base else ""
        out.append(doc(f"{name} is static const struct {struct} {name}[256] of {h.name}{rows}."))
        out.append(f"var {name} = [256]{struct}{{\n")
        for i, e in enumerate(entries):
            if e is None:
                continue
            b, off, bottom, top = e
            values, used = arrays[b][1], arrays[b][2]
            n = top - bottom + 1
            if n <= 0:
                fail(f"{h.name}: {name}[{i}] has an empty range")
            if off + n > len(values):
                fail(f"{h.name}: {name}[{i}] runs past the end of {b}")
            for k in range(off, off + n):
                used[k] = True
            row = [go_value(v) for v in values[off : off + n]]
            gotype = ELEMENT_TYPES[elem]
            out.append(f"\t{i}: {{[]{gotype}{{\n")
            out.extend(line + "\n" for line in wrap(row, "\t\t"))
            out.append(f"\t}}, {bottom}, {top}}},\n")
        out.append("}\n\n")

    for name, (ctype, values, used) in arrays.items():
        if not all(used):
            fail(f"{h.name}: elements of {name} that no index entry refers to")

    text = "".join(out).rstrip("\n") + "\n"
    with path.open("w", encoding="utf-8", newline="\n") as f:
        f.write(text)
    return path.name


def main() -> int:
    if len(sys.argv) > 2:
        fail("usage: cjkgen.py [directory]")
    outdir = Path(sys.argv[1]) if len(sys.argv) == 2 else OUT
    written = [write_header(Header(name), outdir) for name in HEADERS]
    print("cjkgen: wrote " + ", ".join(written) + f" in {outdir}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
