#!/usr/bin/env python3
"""Translate CPython 3.15.3's generated Unicode tables to Go.

This script parses Objects/unicodetype_db.h, Modules/unicodedata_db.h and
Modules/unicodename_db.h. It does not use Python's own unicodedata tables.
Run it from the repository root as:

    python3 -I tools/ucdgen/ucdgen.py
"""

from __future__ import annotations

import ast
import re
import struct
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SRC = ROOT / "third_party" / "cpython-src"
OUT = ROOT / "internal" / "pyunicode"
CPYTHON = "3.15.3"

INT_RE = re.compile(r"0x[0-9a-fA-F]+|[-+]?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?")


def fail(message: str) -> None:
    raise SystemExit("ucdgen: " + message)


def read_header(rel: str) -> str:
    path = SRC / rel
    try:
        return path.read_text(encoding="utf-8")
    except FileNotFoundError:
        fail(f"{path} is missing; run tools/fetch-cpython.sh")


def strip_comments(text: str) -> str:
    # The generated headers do not contain comment-like text inside strings.
    text = re.sub(r"/\*.*?\*/", "", text, flags=re.S)
    return re.sub(r"//[^\n]*", "", text)


def matching_brace(text: str, opening: int) -> int:
    depth = 0
    quote = ""
    escape = False
    for i in range(opening, len(text)):
        c = text[i]
        if quote:
            if escape:
                escape = False
            elif c == "\\":
                escape = True
            elif c == quote:
                quote = ""
            continue
        if c in "\"'":
            quote = c
        elif c == "{":
            depth += 1
        elif c == "}":
            depth -= 1
            if depth == 0:
                return i
    fail("unbalanced braces in generated C header")
    return -1


def extract_initializer(text: str, name: str) -> str:
    m = re.search(r"\b" + re.escape(name) + r"\s*\[\]\s*=\s*\{", text)
    if not m:
        fail(f"array {name} not found")
    opening = m.end() - 1
    closing = matching_brace(text, opening)
    return text[opening + 1 : closing]


def split_top(text: str) -> list[str]:
    out: list[str] = []
    start = 0
    depth = 0
    quote = ""
    escape = False
    for i, c in enumerate(text):
        if quote:
            if escape:
                escape = False
            elif c == "\\":
                escape = True
            elif c == quote:
                quote = ""
            continue
        if c in "\"'":
            quote = c
        elif c == "{":
            depth += 1
        elif c == "}":
            depth -= 1
        elif c == "," and depth == 0:
            out.append(text[start:i].strip())
            start = i + 1
    tail = text[start:].strip()
    if tail:
        out.append(tail)
    return [x for x in out if x]


def parse_int(token: str) -> int:
    token = token.strip()
    if not re.fullmatch(r"[-+]?(?:0x[0-9a-fA-F]+|\d+)", token):
        fail(f"bad integer token {token!r}")
    return int(token, 0)


def parse_define(text: str, name: str) -> int:
    m = re.search(r'^#define\s+' + re.escape(name) + r'\s+(.+)$', text, flags=re.M)
    if not m:
        fail(f"constant {name} not found")
    return parse_int(m.group(1).strip())


def parse_string_define(text: str, name: str) -> str:
    m = re.search(r'^#define\s+' + re.escape(name) + r'\s+"([^"]*)"', text, flags=re.M)
    if not m:
        fail(f"string constant {name} not found")
    return m.group(1)


def numeric_tokens(text: str) -> list[str]:
    return INT_RE.findall(text)


def parse_numeric_array(text: str, name: str) -> list[int]:
    body = extract_initializer(text, name)
    return [parse_int(x) for x in numeric_tokens(body)]


def parse_rows(text: str, name: str, arity: int) -> list[list[int]]:
    body = extract_initializer(text, name)
    rows: list[list[int]] = []
    for entry in split_top(body):
        if not entry.startswith("{"):
            fail(f"bad row in {name}: {entry[:60]!r}")
        vals = [parse_int(x) for x in numeric_tokens(entry)]
        if len(vals) != arity:
            fail(f"row of {name} has {len(vals)} values, want {arity}: {entry[:80]!r}")
        rows.append(vals)
    return rows


def parse_change_rows(text: str, name: str) -> list[tuple[list[int], float]]:
    body = extract_initializer(text, name)
    rows: list[tuple[list[int], float]] = []
    for entry in split_top(body):
        vals = numeric_tokens(entry)
        if len(vals) != 6:
            fail(f"row of {name} has {len(vals)} values, want 6")
        rows.append(([parse_int(x) for x in vals[:5]], float(vals[5])))
    return rows


def parse_string_array(text: str, name: str) -> list[str]:
    body = extract_initializer(text, name)
    vals: list[str] = []
    for entry in split_top(body):
        if entry == "NULL":
            # orochi: Go strings cannot be nil. These entries are only C
            # sentinels and are never indexed by the translated code.
            vals.append("")
            continue
        try:
            x = ast.literal_eval(entry)
        except (SyntaxError, ValueError) as exc:
            fail(f"bad string in {name}: {entry!r}: {exc}")
        if not isinstance(x, str):
            fail(f"non-string in {name}: {entry!r}")
        vals.append(x)
    return vals


def parse_named_sequences(text: str) -> list[tuple[int, list[int]]]:
    body = extract_initializer(text, "named_sequences")
    rows: list[tuple[int, list[int]]] = []
    for entry in split_top(body):
        inner = entry.strip()
        if not (inner.startswith("{") and inner.endswith("}")):
            fail(f"bad named sequence row {inner[:80]!r}")
        parts = split_top(inner[1:-1])
        if len(parts) != 2:
            fail(f"bad named sequence row parts {parts!r}")
        seqlen = parse_int(parts[0])
        seqtxt = parts[1].strip()
        if not (seqtxt.startswith("{") and seqtxt.endswith("}")):
            fail(f"bad named sequence sequence {seqtxt!r}")
        seq = [parse_int(x) for x in split_top(seqtxt[1:-1])]
        if len(seq) != seqlen or seqlen > 4:
            fail(f"bad named sequence length {seqlen}, values {seq!r}")
        seq += [0] * (4 - len(seq))
        rows.append((seqlen, seq))
    return rows


def eval_numeric_expr(expr: str) -> float:
    """Evaluate the simple arithmetic in the generated _PyUnicode_ToNumeric."""
    tree = ast.parse(expr.strip(), mode="eval")

    def ev(node: ast.AST) -> float:
        if isinstance(node, ast.Expression):
            return ev(node.body)
        if isinstance(node, ast.Constant) and isinstance(node.value, (int, float)):
            return float(node.value)
        if isinstance(node, ast.UnaryOp) and isinstance(node.op, (ast.UAdd, ast.USub)):
            v = ev(node.operand)
            return v if isinstance(node.op, ast.UAdd) else -v
        if isinstance(node, ast.BinOp):
            a, b = ev(node.left), ev(node.right)
            if isinstance(node.op, ast.Div):
                return a / b
            if isinstance(node.op, ast.Mult):
                return a * b
            if isinstance(node.op, ast.Add):
                return a + b
            if isinstance(node.op, ast.Sub):
                return a - b
        fail(f"unsupported numeric expression {expr!r}")
        return 0.0

    return ev(tree)


def extract_function(text: str, name: str) -> str:
    m = re.search(r"\b" + re.escape(name) + r"\s*\([^;{}]*\)\s*\{", text, flags=re.S)
    if not m:
        fail(f"function {name} not found")
    opening = m.end() - 1
    closing = matching_brace(text, opening)
    return text[opening + 1 : closing]


def parse_numeric_switch(text: str, name: str) -> list[tuple[int, float]]:
    body = extract_function(text, name)
    result: dict[int, float] = {}
    pending: list[int] = []
    token_re = re.compile(r"case\s+(0x[0-9a-fA-F]+)\s*:|return\s+\(double\)\s*([^;]+);")
    for m in token_re.finditer(body):
        if m.group(1) is not None:
            pending.append(int(m.group(1), 16))
        else:
            if not pending:
                fail(f"return without cases in {name}")
            value = eval_numeric_expr(m.group(2))
            for cp in pending:
                result[cp] = value
            pending.clear()
    if not result:
        fail(f"no cases parsed in {name}")
    return sorted(result.items())


def parse_case_list(text: str, name: str) -> list[int]:
    body = extract_function(text, name)
    vals = [int(x, 16) for x in re.findall(r"case\s+(0x[0-9a-fA-F]+)\s*:", body)]
    if not vals:
        fail(f"no cases parsed in {name}")
    return vals


def parse_normalization_3_2_0(text: str) -> list[tuple[int, int]]:
    body = extract_function(text, "normalization_3_2_0")
    rows = [
        (int(a, 16), int(b, 16))
        for a, b in re.findall(r"case\s+(0x[0-9a-fA-F]+)\s*:\s*return\s+(0x[0-9a-fA-F]+)\s*;", body)
    ]
    if not rows:
        fail("normalization_3_2_0 cases not found")
    return rows


def go_hex(n: int, width: int = 0) -> str:
    if width:
        return "0x" + format(n, "0" + str(width) + "X")
    return hex(n)


def go_string_bytes(data: bytes, chunk_bytes: int = 768) -> str:
    if not data:
        return '""'
    chunks = []
    for pos in range(0, len(data), chunk_bytes):
        chunk = data[pos : pos + chunk_bytes]
        chunks.append('"' + "".join(f"\\x{b:02x}" for b in chunk) + '"')
    if len(chunks) == 1:
        return chunks[0]
    return chunks[0] + " +\n\t" + " +\n\t".join(chunks[1:])


def pack_unsigned(vals: list[int], width: int, name: str) -> bytes:
    limit = 1 << (width * 8)
    out = bytearray()
    for v in vals:
        if not 0 <= v < limit:
            fail(f"value {v} in {name} does not fit uint{width * 8}")
        out += v.to_bytes(width, "little")
    return bytes(out)


def pack_numeric_entries(rows: list[tuple[int, float]]) -> bytes:
    out = bytearray()
    for cp, value in rows:
        out += cp.to_bytes(4, "little")
        out += struct.pack("<d", value)
    return bytes(out)


def emit_packed(f, name: str, data: bytes, count: int) -> None:
    f.write(f"const {name}_len = {count}\n")
    f.write(f"const {name} = {go_string_bytes(data)}\n\n")


def emit_rows(f, type_name: str, var_name: str, rows: list[list[int]], fields: list[str]) -> None:
    f.write(f"var {var_name} = []{type_name}{{\n")
    for row in rows:
        vals = ", ".join(f"{field}: {value}" for field, value in zip(fields, row))
        f.write("\t{" + vals + "},\n")
    f.write("}\n\n")


def go_quote(s: str) -> str:
    return '"' + s.replace("\\", "\\\\").replace('"', '\\"').replace("\n", "\\n").replace("\t", "\\t") + '"'


def emit_string_list(f, name: str, values: list[str]) -> None:
    f.write(f"var {name} = []string{{\n")
    for x in values:
        f.write(f"\t{go_quote(x)},\n")
    f.write("}\n\n")


def generated_comment(header: str) -> str:
    return f"// Code generated by tools/ucdgen from {header} of CPython {CPYTHON}. DO NOT EDIT.\n\n"


def write_unicodetype() -> None:
    rel = "Objects/unicodetype_db.h"
    text = strip_comments(read_header(rel))

    type_rows = parse_rows(text, "_PyUnicode_TypeRecords", 6)
    extended = parse_numeric_array(text, "_PyUnicode_ExtendedCase")
    index1 = parse_numeric_array(text, "index1")
    index2 = parse_numeric_array(text, "index2")
    numeric = parse_numeric_switch(text, "_PyUnicode_ToNumeric")
    whitespace = parse_case_list(text, "_PyUnicode_IsWhitespace")
    linebreak = parse_case_list(text, "_PyUnicode_IsLinebreak")
    shift = parse_define(text, "SHIFT")

    with (OUT / "zunicodetype_db.go").open("w", encoding="utf-8", newline="\n") as f:
        f.write(generated_comment(rel))
        f.write("package pyunicode\n\n")
        f.write('import "math"\n\n')
        f.write(f"const unicodetype_SHIFT = {shift}\n\n")

        emit_rows(
            f,
            "_PyUnicode_TypeRecord",
            "_PyUnicode_TypeRecords",
            type_rows,
            ["Upper", "Lower", "Title", "Decimal", "Digit", "Flags"],
        )

        f.write("var _PyUnicode_ExtendedCase = []rune{\n")
        for i in range(0, len(extended), 12):
            f.write("\t" + ", ".join(go_hex(x) for x in extended[i : i + 12]) + ",\n")
        f.write("}\n\n")

        emit_packed(f, "unicodetype_index1", pack_unsigned(index1, 2, "index1"), len(index1))
        emit_packed(f, "unicodetype_index2", pack_unsigned(index2, 2, "index2"), len(index2))
        emit_packed(f, "unicodetype_numeric", pack_numeric_entries(numeric), len(numeric))

        f.write("func _PyUnicode_ToNumeric(ch rune) float64 {\n")
        f.write("\tlo, hi := 0, unicodetype_numeric_len\n")
        f.write("\tfor lo < hi {\n")
        f.write("\t\tmid := (lo + hi) / 2\n")
        f.write("\t\tcp := rune(packedU32(unicodetype_numeric, mid*12))\n")
        f.write("\t\tif ch == cp {\n")
        f.write("\t\t\treturn math.Float64frombits(packedU64(unicodetype_numeric, mid*12+4))\n")
        f.write("\t\t}\n")
        f.write("\t\tif uint32(ch) < uint32(cp) {\n")
        f.write("\t\t\thi = mid\n")
        f.write("\t\t} else {\n")
        f.write("\t\t\tlo = mid + 1\n")
        f.write("\t\t}\n")
        f.write("\t}\n")
        f.write("\treturn -1.0\n")
        f.write("}\n\n")

        for fname, vals in [("_PyUnicode_IsWhitespace", whitespace), ("_PyUnicode_IsLinebreak", linebreak)]:
            f.write(f"func {fname}(ch rune) bool {{\n")
            f.write("\tswitch ch {\n")
            for i in range(0, len(vals), 8):
                f.write("\tcase " + ", ".join(go_hex(x, 4) for x in vals[i : i + 8]) + ":\n")
                f.write("\t\treturn true\n")
            f.write("\t}\n")
            f.write("\treturn false\n")
            f.write("}\n\n")


def write_unicodedata() -> None:
    rel = "Modules/unicodedata_db.h"
    text = strip_comments(read_header(rel))

    records = parse_rows(text, "_PyUnicode_Database_Records", 9)
    nfc_first = parse_rows(text, "nfc_first", 3)
    nfc_last = parse_rows(text, "nfc_last", 3)
    categories = parse_string_array(text, "_PyUnicode_CategoryNames")
    bidirectional = parse_string_array(text, "_PyUnicode_BidirectionalNames")
    widths = parse_string_array(text, "_PyUnicode_EastAsianWidthNames")
    grapheme_names = parse_string_array(text, "_PyUnicode_GraphemeBreakNames")
    indic_names = parse_string_array(text, "_PyUnicode_IndicConjunctBreakNames")
    block_names = parse_string_array(text, "_PyUnicode_BlockNames")
    blocks = parse_rows(text, "_PyUnicode_Blocks", 3)
    prefixes = parse_string_array(text, "decomp_prefix")
    index1 = parse_numeric_array(text, "index1")
    index2 = parse_numeric_array(text, "index2")
    decomp_data = parse_numeric_array(text, "decomp_data")
    decomp_index1 = parse_numeric_array(text, "decomp_index1")
    decomp_index2 = parse_numeric_array(text, "decomp_index2")
    comp_index = parse_numeric_array(text, "comp_index")
    comp_data = parse_numeric_array(text, "comp_data")
    changes = parse_change_rows(text, "change_records_3_2_0")
    changes_index = parse_numeric_array(text, "changes_3_2_0_index")
    changes_data = parse_numeric_array(text, "changes_3_2_0_data")
    normalization = parse_normalization_3_2_0(text)
    version = parse_string_define(text, "UNIDATA_VERSION")
    shift = parse_define(text, "SHIFT")
    total_first = parse_define(text, "TOTAL_FIRST")
    total_last = parse_define(text, "TOTAL_LAST")
    decomp_shift = parse_define(text, "DECOMP_SHIFT")
    comp_shift = parse_define(text, "COMP_SHIFT")
    block_count = parse_define(text, "BLOCK_COUNT")
    if len(blocks) != block_count:
        fail(f"_PyUnicode_Blocks has {len(blocks)} rows, BLOCK_COUNT is {block_count}")
    gcb_constants = {
        name: parse_define(text, name)
        for name in [
            "GCB_Other",
            "GCB_Prepend",
            "GCB_CR",
            "GCB_LF",
            "GCB_Control",
            "GCB_Extend",
            "GCB_Regional_Indicator",
            "GCB_SpacingMark",
            "GCB_L",
            "GCB_V",
            "GCB_T",
            "GCB_LV",
            "GCB_LVT",
            "GCB_ZWJ",
        ]
    }
    incb_constants = {
        name: parse_define(text, name)
        for name in ["InCB_None", "InCB_Linker", "InCB_Consonant", "InCB_Extend"]
    }

    with (OUT / "zunicodedata_db.go").open("w", encoding="utf-8", newline="\n") as f:
        f.write(generated_comment(rel))
        f.write("package pyunicode\n\n")
        f.write(f'const UNIDATA_VERSION = "{version}"\n\n')
        f.write(f"const unicodedata_SHIFT = {shift}\n")
        f.write(f"const TOTAL_FIRST = {total_first}\n")
        f.write(f"const TOTAL_LAST = {total_last}\n")
        f.write(f"const DECOMP_SHIFT = {decomp_shift}\n")
        f.write(f"const COMP_SHIFT = {comp_shift}\n")
        f.write(f"const BLOCK_COUNT = {block_count}\n")
        for name, value in gcb_constants.items():
            f.write(f"const {name} = {value}\n")
        for name, value in incb_constants.items():
            f.write(f"const {name} = {value}\n")
        f.write("\n")

        emit_rows(
            f,
            "_PyUnicode_DatabaseRecord",
            "_PyUnicode_Database_Records",
            records,
            [
                "Category",
                "Combining",
                "Bidirectional",
                "Mirrored",
                "EastAsianWidth",
                "NormalizationQuickCheck",
                "GraphemeClusterBreak",
                "Incb",
                "ExtPict",
            ],
        )
        emit_rows(f, "reindex", "nfc_first", nfc_first, ["Start", "Count", "Index"])
        emit_rows(f, "reindex", "nfc_last", nfc_last, ["Start", "Count", "Index"])
        emit_string_list(f, "_PyUnicode_CategoryNames", categories)
        emit_string_list(f, "_PyUnicode_BidirectionalNames", bidirectional)
        emit_string_list(f, "_PyUnicode_EastAsianWidthNames", widths)
        emit_string_list(f, "_PyUnicode_GraphemeBreakNames", grapheme_names)
        emit_string_list(f, "_PyUnicode_IndicConjunctBreakNames", indic_names)
        emit_string_list(f, "_PyUnicode_BlockNames", block_names)
        emit_rows(f, "_PyUnicode_Block", "_PyUnicode_Blocks", blocks, ["Start", "End", "Name"])
        emit_string_list(f, "decomp_prefix", prefixes)

        emit_packed(f, "unicodedata_index1", pack_unsigned(index1, 2, "index1"), len(index1))
        emit_packed(f, "unicodedata_index2", pack_unsigned(index2, 2, "index2"), len(index2))
        emit_packed(f, "decomp_data", pack_unsigned(decomp_data, 4, "decomp_data"), len(decomp_data))
        emit_packed(f, "decomp_index1", pack_unsigned(decomp_index1, 1, "decomp_index1"), len(decomp_index1))
        emit_packed(f, "decomp_index2", pack_unsigned(decomp_index2, 2, "decomp_index2"), len(decomp_index2))
        emit_packed(f, "comp_index", pack_unsigned(comp_index, 2, "comp_index"), len(comp_index))
        emit_packed(f, "comp_data", pack_unsigned(comp_data, 4, "comp_data"), len(comp_data))

        f.write("var change_records_3_2_0 = []changeRecord{\n")
        for vals, numeric in changes:
            f.write("\t{")
            f.write(", ".join(str(x) for x in vals))
            f.write(", " + repr(numeric))
            f.write("},\n")
        f.write("}\n\n")
        emit_packed(f, "changes_3_2_0_index", pack_unsigned(changes_index, 1, "changes_3_2_0_index"), len(changes_index))
        emit_packed(f, "changes_3_2_0_data", pack_unsigned(changes_data, 1, "changes_3_2_0_data"), len(changes_data))

        f.write("func normalization_3_2_0(n rune) rune {\n")
        f.write("\tswitch n {\n")
        for old, new in normalization:
            f.write(f"\tcase {go_hex(old)}:\n\t\treturn {go_hex(new)}\n")
        f.write("\tdefault:\n\t\treturn 0\n\t}\n}\n\n")


def write_unicodename() -> None:
    rel = "Modules/unicodename_db.h"
    text = strip_comments(read_header(rel))

    dawg = parse_numeric_array(text, "packed_name_dawg")
    pos_to_cp = parse_numeric_array(text, "dawg_pos_to_codepoint")
    cp_index1 = parse_numeric_array(text, "dawg_codepoint_to_pos_index1")
    cp_index2 = parse_numeric_array(text, "dawg_codepoint_to_pos_index2")
    aliases = parse_numeric_array(text, "name_aliases")
    sequences = parse_named_sequences(text)
    ranges = parse_rows(text, "derived_name_ranges", 3)
    prefixes = parse_string_array(text, "derived_name_prefixes")

    constants = {}
    for name in [
        "NAME_MAXLEN",
        "DAWG_CODEPOINT_TO_POS_SHIFT",
        "DAWG_CODEPOINT_TO_POS_NOTFOUND",
        "aliases_start",
        "aliases_end",
        "named_sequences_start",
        "named_sequences_end",
    ]:
        m = re.search(r"\b" + re.escape(name) + r"\s*(?:=|\s)\s*(0x[0-9a-fA-F]+|\d+)", text)
        if not m:
            fail(f"constant {name} not found")
        constants[name] = parse_int(m.group(1))

    with (OUT / "zunicodename_db.go").open("w", encoding="utf-8", newline="\n") as f:
        f.write(generated_comment(rel))
        f.write("package pyunicode\n\n")
        for name in [
            "NAME_MAXLEN",
            "DAWG_CODEPOINT_TO_POS_SHIFT",
            "DAWG_CODEPOINT_TO_POS_NOTFOUND",
            "aliases_start",
            "aliases_end",
            "named_sequences_start",
            "named_sequences_end",
        ]:
            f.write(f"const {name} = {go_hex(constants[name])}\n")
        f.write("\n")

        emit_packed(f, "packed_name_dawg", pack_unsigned(dawg, 1, "packed_name_dawg"), len(dawg))
        emit_packed(f, "dawg_pos_to_codepoint", pack_unsigned(pos_to_cp, 4, "dawg_pos_to_codepoint"), len(pos_to_cp))
        emit_packed(f, "dawg_codepoint_to_pos_index1", pack_unsigned(cp_index1, 1, "dawg_codepoint_to_pos_index1"), len(cp_index1))
        emit_packed(f, "dawg_codepoint_to_pos_index2", pack_unsigned(cp_index2, 2, "dawg_codepoint_to_pos_index2"), len(cp_index2))
        emit_packed(f, "name_aliases", pack_unsigned(aliases, 4, "name_aliases"), len(aliases))

        f.write("var named_sequences = []namedSequence{\n")
        for seqlen, seq in sequences:
            f.write(f"\t{{SeqLen: {seqlen}, Seq: [4]uint16{{{', '.join(go_hex(x) for x in seq)}}}}},\n")
        f.write("}\n\n")

        emit_rows(f, "derivedNameRange", "derived_name_ranges", ranges, ["First", "Last", "PrefixID"])
        emit_string_list(f, "derived_name_prefixes", prefixes)


def trim_final_blank(path: Path) -> None:
    data = path.read_bytes()
    if data.endswith(b"\n\n"):
        path.write_bytes(data[:-1])


def main() -> int:
    if not OUT.is_dir():
        fail(f"{OUT} does not exist")
    write_unicodetype()
    write_unicodedata()
    write_unicodename()
    for name in ["zunicodetype_db.go", "zunicodedata_db.go", "zunicodename_db.go"]:
        trim_final_blank(OUT / name)
    return 0


if __name__ == "__main__":
    sys.exit(main())
