#!/usr/bin/env python3
"""Generate internal/parser/zparser.go from CPython's Grammar/python.gram.

This is a Go target for pegen, modeled on Tools/peg_generator/pegen/
c_generator.py. Rules, alternatives, memoization, left recursion and loops
are emitted as the C generator emits them, with the same artificial rules
(pegen's own call maker names them, so _tmp_5 here is _tmp_5 in CPython's
Parser/parser.c). Each action, a C expression, is translated to Go with the
types of the parser runtime (internal/parser) and of the AST
(internal/ast/zast.go), which this script reads from their Go sources.

Usage (from the repository root):

    python3 -I tools/pegen_go/generate.py [cpython-src] [out.go]
"""

import ast as pyast
import os
import re
import subprocess
import sys
from contextlib import contextmanager

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
CPYTHON = sys.argv[1] if len(sys.argv) > 1 else os.path.join(ROOT, "third_party", "cpython-src")
OUT = sys.argv[2] if len(sys.argv) > 2 else os.path.join(ROOT, "internal", "parser", "zparser.go")

sys.path.insert(0, os.path.join(CPYTHON, "Tools", "peg_generator"))

from pegen.build import build_parser, generate_token_definitions  # noqa: E402
from pegen.c_generator import CCallMakerVisitor, FunctionCall, NodeTypes  # noqa: E402
from pegen.grammar import Alt, GrammarVisitor, NamedItem, Rhs, Rule  # noqa: E402
from pegen.parser_generator import ParserGenerator  # noqa: E402


def camel(name):
    return "".join(p[:1].upper() + p[1:] for p in name.split("_"))


class TranslateError(Exception):
    pass


# ---------------------------------------------------------------------------
# Go declarations read from the sources of internal/ast and internal/parser.

GO_BUILTINS = {"any", "int", "string", "bool", "byte", "rune", "uint8", "float64", "complex128", "error"}


def split_top(s, sep=","):
    """Splits s at sep outside brackets."""
    parts, depth, cur = [], 0, []
    for ch in s:
        if ch in "([{":
            depth += 1
        elif ch in ")]}":
            depth -= 1
        if ch == sep and depth == 0:
            parts.append("".join(cur))
            cur = []
        else:
            cur.append(ch)
    if "".join(cur).strip():
        parts.append("".join(cur))
    return [p.strip() for p in parts]


class GoTypes:
    def __init__(self):
        self.aliases = {}  # qualified name -> type
        self.ifaces = {"any"}
        self.structs = {}  # qualified name -> (fields {GoName: type}, embedded [type])
        self.funcs = {}  # name -> (params [(name, type)], result type or None)
        self.generic = set()  # names of generic functions
        self.consts = {}  # name as written in package parser code -> (code, type)
        self.located = set()  # interface types with GetLoc

    def qualify(self, t, pkg):
        t = t.strip()
        if not pkg:
            return t
        return re.sub(r"(?<![\w.])([A-Z]\w*)", lambda m: f"{pkg}.{m.group(1)}", t)

    def resolve(self, t):
        if t.startswith("[]"):
            return "[]" + self.resolve(t[2:])
        if t.startswith("..."):
            return "..." + self.resolve(t[3:])
        if t.startswith("*"):
            return "*" + self.resolve(t[1:])
        if t in self.aliases:
            return self.resolve(self.aliases[t])
        return t

    def load(self, path, pkg):
        lines = open(path).read().split("\n")
        q = lambda name: f"{pkg}.{name}" if pkg else name
        i = 0
        while i < len(lines):
            line = lines[i]
            if line.startswith("type ("):
                i += 1
                while lines[i].strip() != ")":
                    self._typespec(lines[i].split("//")[0].strip(), pkg)
                    i += 1
            elif line.startswith("type "):
                spec = line[5:].split("//")[0].strip()
                if spec.endswith("struct {"):
                    name = spec.split()[0]
                    fields, embedded = {}, []
                    i += 1
                    while lines[i] != "}":
                        f = re.sub(r"`[^`]*`", "", lines[i]).split("//")[0].strip()
                        if f:
                            m = re.match(r"^(\w+(?:\s*,\s*\w+)*)\s+(\S.*)$", f)
                            if m:
                                for n in m.group(1).split(","):
                                    fields[n.strip()] = self.qualify(m.group(2).strip(), pkg)
                            else:
                                embedded.append(self.qualify(f, pkg))
                        i += 1
                    self.structs[q(name)] = (fields, embedded)
                elif spec.endswith("interface {"):
                    name = spec.split()[0]
                    self.ifaces.add(q(name))
                    i += 1
                    while lines[i] != "}":
                        if "GetLoc()" in lines[i]:
                            self.located.add(q(name))
                        i += 1
                else:
                    self._typespec(spec, pkg)
            elif line.startswith("const ("):
                cur = None
                i += 1
                while lines[i].strip() != ")":
                    c = lines[i].split("//")[0].strip()
                    if c:
                        m = re.match(r"(\w+)(?:\s+([\w.*\[\]]+))?(?:\s*=\s*(.*))?$", c)
                        name, typ, val = m.groups()
                        if typ:
                            cur = self.qualify(typ, pkg)
                        elif val is not None:
                            cur = "untyped"
                        if name != "_":
                            self.consts[q(name)] = (q(name), cur)
                    i += 1
            elif line.startswith("const "):
                m = re.match(r"const (\w+)(?:\s+([\w.*\[\]]+))?\s*=", line)
                if m:
                    name, typ = m.groups()
                    self.consts[q(name)] = (q(name), self.qualify(typ, pkg) if typ else "untyped")
            elif line.startswith("func ") and not line.startswith("func ("):
                self._func(line, pkg)
            i += 1

    def _typespec(self, spec, pkg):
        if not spec:
            return
        m = re.match(r"(\w+)\s*=\s*(.+)$", spec)
        if m:
            self.aliases[self.qualify(m.group(1), pkg) if pkg else m.group(1)] = self.qualify(m.group(2), pkg)
            return
        m = re.match(r"(\w+)\s+(.+)$", spec)
        if m and m.group(2) == "any":
            # A defined type over any (ast.ConstantValue) is an interface.
            self.ifaces.add(f"{pkg}.{m.group(1)}" if pkg else m.group(1))

    def _func(self, line, pkg):
        m = re.match(r"func (\w+)(\[[^\]]*\])?\(", line)
        name = m.group(1)
        if m.group(2):
            self.generic.add(name)
            return
        start = m.end() - 1
        depth = 0
        for j in range(start, len(line)):
            if line[j] == "(":
                depth += 1
            elif line[j] == ")":
                depth -= 1
                if depth == 0:
                    break
        params_s = line[start + 1 : j]
        result = line[j + 1 :].split("{", 1)[0].strip() or None
        params, pending = [], []
        for part in split_top(params_s):
            if not part:
                continue
            bits = part.split(None, 1)
            if len(bits) == 1:
                pending.append(bits[0])
                continue
            typ = self.qualify(bits[1], pkg)
            for n in pending + [bits[0]]:
                params.append((n, typ))
            pending = []
        assert not pending, line
        qname = f"{pkg}.{name}" if pkg else name
        self.funcs[qname] = (params, self.qualify(result, pkg) if result else None)


# ---------------------------------------------------------------------------
# C expressions of grammar actions.

C_TOKEN_RE = re.compile(
    r"""(?P<ws>\s+)
      | (?P<str>"(?:[^"\\]|\\.)*")
      | (?P<num>\d+)
      | (?P<id>[A-Za-z_]\w*)
      | (?P<op>->|==|!=|<=|>=|&&|\|\||[-+*/%<>!?:()\[\],.&])
    """,
    re.X,
)

PARSER_STRUCTS = {
    "CmpopExprPair", "KeyValuePair", "KeyPatternPair", "NameDefaultPair", "SlashWithDefault",
    "StarEtc", "AugOperator", "KeywordOrStarred", "ResultTokenWithMetadata", "Token",
}


def is_ctype_name(name):
    return (
        name.endswith("_ty")
        or (name.startswith("asdl_") and name.endswith("seq"))
        or name in {"void", "int", "char", "PyObject", "identifier"}
        or name in PARSER_STRUCTS
    )


def c_tokenize(text):
    toks, pos = [], 0
    while pos < len(text):
        m = C_TOKEN_RE.match(text, pos)
        if not m:
            raise TranslateError(f"cannot tokenize {text[pos:]!r}")
        pos = m.end()
        if m.lastgroup != "ws":
            toks.append((m.lastgroup, m.group()))
    return toks


class CExprParser:
    BINOPS = [["||"], ["&&"], ["==", "!="], ["<", ">", "<=", ">="], ["+", "-"], ["*", "/", "%"]]

    def __init__(self, text):
        self.toks = c_tokenize(text)
        self.i = 0

    def peek(self, k=0):
        j = self.i + k
        return self.toks[j][1] if j < len(self.toks) else None

    def peek_kind(self, k=0):
        j = self.i + k
        return self.toks[j][0] if j < len(self.toks) else None

    def next(self):
        t = self.toks[self.i]
        self.i += 1
        return t

    def expect(self, v):
        t = self.next()
        if t[1] != v:
            raise TranslateError(f"expected {v!r}, got {t[1]!r}")

    def parse(self):
        e = self.ternary()
        if self.i != len(self.toks):
            raise TranslateError(f"trailing tokens {self.toks[self.i:]}")
        return e

    def ternary(self):
        c = self.binary(0)
        if self.peek() == "?":
            self.next()
            a = self.ternary()
            self.expect(":")
            b = self.ternary()
            return ("ternary", c, a, b)
        return c

    def binary(self, level):
        if level == len(self.BINOPS):
            return self.unary()
        left = self.binary(level + 1)
        while self.peek() in self.BINOPS[level]:
            op = self.next()[1]
            right = self.binary(level + 1)
            left = ("binary", op, left, right)
        return left

    def type_at(self, k):
        """Returns (type text, token count) if a C type starts at offset k."""
        if self.peek_kind(k) != "id" or not is_ctype_name(self.peek(k)):
            return None
        n, text = 1, self.peek(k)
        while self.peek(k + n) == "*":
            text += "*"
            n += 1
        return text, n

    def unary(self):
        t = self.peek()
        if t in ("!", "-"):
            self.next()
            return ("unary", t, self.unary())
        if t == "(":
            ty = self.type_at(1)
            if ty and self.peek(1 + ty[1]) == ")":
                self.i += 2 + ty[1]
                return ("cast", ty[0], self.unary())
        return self.postfix()

    def postfix(self):
        e = self.primary()
        while True:
            t = self.peek()
            if t == "(":
                self.next()
                args = []
                if self.peek() != ")":
                    while True:
                        ty = self.type_at(0)
                        if ty and self.peek(ty[1]) in (",", ")"):
                            self.i += ty[1]
                            args.append(("type", ty[0]))
                        else:
                            args.append(self.ternary())
                        if self.peek() == ",":
                            self.next()
                            continue
                        break
                self.expect(")")
                e = ("call", e, args)
            elif t == "[":
                self.next()
                idx = self.ternary()
                self.expect("]")
                e = ("index", e, idx)
            elif t in ("->", "."):
                self.next()
                kind, name = self.next()
                if kind != "id":
                    raise TranslateError(f"expected a field name, got {name!r}")
                e = ("field", e, name, t == "->")
            else:
                return e

    def primary(self):
        kind, t = self.next()
        if t == "(":
            e = self.ternary()
            self.expect(")")
            return ("paren", e)
        if kind in ("id", "num", "str"):
            return (kind, t)
        raise TranslateError(f"unexpected {t!r}")


# Go operator precedences, for parenthesizing.
PREC = {"||": 1, "&&": 2, "==": 3, "!=": 3, "<": 3, ">": 3, "<=": 3, ">=": 3, "+": 4, "-": 4, "*": 5, "/": 5, "%": 5}
PRIMARY = 7
UNARY = 6

LOC_FIELDS = {"lineno", "col_offset", "end_lineno", "end_col_offset"}

# Macros that use the parser variable p implicitly in C, and are functions of
# package parser that take it.
IMPLICIT_P = {
    "RAISE_SYNTAX_ERROR",
    "RAISE_INDENTATION_ERROR",
    "RAISE_SYNTAX_ERROR_ON_NEXT_TOKEN",
    "RAISE_SYNTAX_ERROR_KNOWN_RANGE",
    "RAISE_SYNTAX_ERROR_KNOWN_LOCATION",
    "RAISE_SYNTAX_ERROR_STARTING_FROM",
    "RAISE_SYNTAX_ERROR_INVALID_TARGET",
}

# CPython's singletons, as constants of the AST.
PY_SINGLETONS = {"Py_None": "ast.None", "Py_True": "true", "Py_False": "false", "Py_Ellipsis": "ast.Ellipsis"}

EXTRA_ARGS = ["_start_lineno", "_start_col_offset", "_end_lineno", "_end_col_offset"]


class R:
    """A translated expression: Go code, its Go type and precedence."""

    def __init__(self, code, type, prec=PRIMARY):
        self.code, self.type, self.prec = code, type, prec

    def wrap(self, prec):
        return self.code if self.prec >= prec else f"({self.code})"


class Translator:
    def __init__(self, gen, vars):
        self.gen = gen
        self.t = gen.types
        self.vars = vars  # local name -> Go type

    # Types.

    def kind(self, t):
        if t.startswith("[]"):
            return "seq"
        if t.startswith("*"):
            return "ptr"
        if t.startswith("func("):
            return "func"
        if t in self.t.ifaces:
            return "iface"
        return "value"

    def zero(self, t):
        if self.kind(t) in ("seq", "ptr", "func", "iface"):
            return "nil"
        if t == "string":
            return '""'
        if t == "bool":
            return "false"
        return "0"

    def elem(self, t):
        assert t.startswith("[]"), t
        return t[2:]

    def has_loc(self, t):
        if t in self.t.located:
            return True
        if t.startswith("*"):
            return self.field_type(t[1:], "Lineno") == "int"
        return False

    def field_type(self, struct, name):
        if struct not in self.t.structs:
            return None
        fields, embedded = self.t.structs[struct]
        if name in fields:
            return self.t.resolve(fields[name])
        for e in embedded:
            ft = self.field_type(e, name)
            if ft:
                return ft
        return None

    def go_of_ctype(self, ct):
        ct = ct.replace(" ", "")
        if ct == "void*":
            return "any"
        if ct == "int":
            return "int"
        if ct == "asdl_seq*":
            return "[]any"
        if ct == "asdl_int_seq*":
            # The parser's only int sequences hold comparison operators.
            return "[]ast.CmpopTy"
        if ct == "asdl_identifier_seq*":
            return "[]string"
        m = re.fullmatch(r"asdl_(\w+)_seq\*", ct)
        if m:
            return "[]" + self.go_of_ctype(m.group(1) + "_ty")
        m = re.fullmatch(r"(\w+)_ty", ct)
        if m:
            t = self.t.resolve(f"ast.{camel(m.group(1))}Ty")
            if t not in self.t.ifaces and not t.startswith("*"):
                raise TranslateError(f"unknown C type {ct}")
            return t
        if ct == "identifier":
            return "string"
        m = re.fullmatch(r"(\w+)\*", ct)
        if m and m.group(1) in PARSER_STRUCTS:
            return "*" + m.group(1)
        raise TranslateError(f"unknown C type {ct}")

    def conv(self, r, to):
        """Converts r to type to as C converts implicitly or by a cast."""
        frm = r.type
        if to is None or frm == to:
            return r.code
        if to.startswith("..."):
            to = to[3:]
        if frm == "NULL":
            return self.zero(to)
        if frm == "untyped":
            return r.code
        if to == "bool":
            return self.truth(r)
        kf, kt = self.kind(frm), self.kind(to)
        if to == "any":
            if kf == "ptr":
                return f"ptrAny({r.code})"
            if kf == "seq":
                return f"seqAny({r.code})"
            return r.code
        if frm == "any":
            if kt == "seq":
                return f"seqFromAny[{self.elem(to)}]({r.code})"
            return f"cast[{to}]({r.code})"
        if kf == "seq" and kt == "seq":
            ef, et = self.elem(frm), self.elem(to)
            if ef == "any":
                return f"seqCast[{et}]({r.code})"
            if et == "any":
                return f"seqGeneric({r.code})"
        if kt == "iface":
            if kf == "iface" or (to == "located" and self.has_loc(frm)):
                return r.code
        if kf == "value" and kt == "value" and {frm, to} <= {"int", "untyped"}:
            return r.code
        raise TranslateError(f"cannot convert {r.code} from {frm} to {to}")

    def truth(self, r):
        t = r.type
        if t == "bool":
            return r.code
        if self.kind(t) in ("seq", "ptr", "iface", "func"):
            return f"{r.wrap(4)} != nil"
        return f"{r.wrap(4)} != 0"

    def unify(self, a, b):
        if a.type == "NULL":
            return b.type
        if b.type == "NULL" or a.type == b.type:
            return a.type
        if "any" in (a.type, b.type):
            return "any"
        raise TranslateError(f"ternary of {a.type} and {b.type}")

    # Expressions.

    def tr(self, n, want=None):
        k = n[0]
        if k == "id":
            return self.tr_id(n[1])
        if k == "num":
            return R(n[1], "untyped")
        if k == "str":
            # C and Go string literals agree but on \'.
            return R(n[1].replace("\\'", "'"), "string")
        if k == "paren":
            return self.tr(n[1], want)
        if k == "cast":
            to = self.go_of_ctype(n[1])
            r = self.tr(n[2], to)
            return R(self.conv(r, to), to, PRIMARY if r.type != to else r.prec)
        if k == "unary":
            r = self.tr(n[2])
            if n[1] == "!":
                return R("!" + R(self.truth(r), "bool", 3 if r.type != "bool" else r.prec).wrap(UNARY), "bool", UNARY)
            return R("-" + r.wrap(UNARY), r.type, UNARY)
        if k == "binary":
            return self.tr_binary(n)
        if k == "ternary":
            c = self.tr(n[1])
            a = self.tr(n[2], want)
            b = self.tr(n[3], want)
            typ = want or self.unify(a, b)
            if typ.startswith("..."):
                typ = typ[3:]
            ac, bc = self.conv(a, typ), self.conv(b, typ)
            return R(f"func() {typ} {{ if {self.truth(c)} {{ return {ac} }}; return {bc} }}()", typ)
        if k == "index":
            base = self.tr(n[1])
            idx = self.tr(n[2], "int")
            if self.kind(base.type) != "seq":
                raise TranslateError(f"index of {base.type}")
            return R(f"{base.wrap(PRIMARY)}[{self.conv(idx, 'int')}]", self.elem(base.type))
        if k == "field":
            return self.tr_field(n)
        if k == "call":
            return self.tr_call(n)
        if k == "type":
            raise TranslateError("a type outside a macro call")
        raise TranslateError(f"unknown node {n}")

    def tr_id(self, name):
        if name == "NULL":
            return R("nil", "NULL")
        if name in self.vars:
            return R(name, self.vars[name])
        if name == "p":
            return R("p", "*Parser")
        if name in PY_SINGLETONS:
            return R(PY_SINGLETONS[name], "ast.ConstantValue")
        if name in self.t.consts:
            code, typ = self.t.consts[name]
            return R(code, self.t.resolve(typ))
        if f"ast.{name}" in self.t.consts:
            code, typ = self.t.consts[f"ast.{name}"]
            return R(code, self.t.resolve(typ))
        raise TranslateError(f"unknown name {name}")

    def tr_binary(self, n):
        op, l, r = n[1], n[2], n[3]
        p = PREC[op]
        if op in ("&&", "||"):
            a, b = self.tr(l), self.tr(r)
            ac = R(self.truth(a), "bool", a.prec if a.type == "bool" else 3)
            bc = R(self.truth(b), "bool", b.prec if b.type == "bool" else 3)
            return R(f"{ac.wrap(p)} {op} {bc.wrap(p + 1)}", "bool", p)
        a, b = self.tr(l), self.tr(r)
        if op in ("==", "!=", "<", ">", "<=", ">="):
            if a.type == "NULL" or b.type == "NULL":
                x = b if a.type == "NULL" else a
                return R(f"{x.wrap(p + 1)} {op} nil", "bool", p)
            return R(f"{a.wrap(p + 1)} {op} {b.wrap(p + 1)}", "bool", p)
        typ = b.type if a.type == "untyped" else a.type
        return R(f"{a.wrap(p)} {op} {b.wrap(p + 1)}", typ, p)

    def tr_field(self, n):
        _, base_n, name, arrow = n
        # a->v.Kind.field: the field of a node of a sum type.
        if not arrow and base_n[0] == "field" and not base_n[3]:
            inner = base_n[1]
            if inner[0] == "field" and inner[3] and inner[2] == "v":
                base = self.tr(inner[1])
                variant = base_n[2]
                if self.kind(base.type) != "iface":
                    raise TranslateError(f"->v of {base.type}")
                ft = self.field_type(f"ast.{variant}", camel(name))
                if ft is None:
                    raise TranslateError(f"no field {name} in {variant}")
                return R(f"{base.wrap(PRIMARY)}.(*ast.{variant}).{camel(name)}", ft)
        if not arrow:
            raise TranslateError(f"field access .{name}")
        base = self.tr(base_n)
        bt = base.type
        if self.kind(bt) == "iface":
            if name in LOC_FIELDS and bt in self.t.located:
                return R(f"{base.wrap(PRIMARY)}.GetLoc().{camel(name)}", "int")
            if name == "kind":
                return R(f"{base.wrap(PRIMARY)}.NodeKind()", "ast.Kind")
            raise TranslateError(f"{bt}->{name}")
        if bt.startswith("*"):
            ft = self.field_type(bt[1:], camel(name))
            if ft is None:
                raise TranslateError(f"no field {name} in {bt}")
            return R(f"{base.wrap(PRIMARY)}.{camel(name)}", ft)
        raise TranslateError(f"{bt}->{name}")

    def args_of(self, nodes):
        """Expands EXTRA and drops p->arena, as Go's functions take no arena."""
        out = []
        for a in nodes:
            if a == ("id", "EXTRA"):
                out.extend(("go", x, "int") for x in EXTRA_ARGS)
            elif a == ("field", ("id", "p"), "arena", True):
                continue
            else:
                out.append(a)
        return out

    def tr_arg(self, a, want):
        if a[0] == "go":
            return R(a[1], a[2])
        return self.tr(a, want)

    def tr_call(self, n):
        fn_n, args = n[1], n[2]
        if fn_n[0] != "id":
            raise TranslateError("call of a non-name")
        fn = fn_n[1]
        if fn in ("CHECK", "CHECK_NULL_ALLOWED"):
            to = self.go_of_ctype(args[0][1])
            r = self.tr(args[1], to)
            helper = "CHECK_CALL" if fn == "CHECK" else "CHECK_CALL_NULL_ALLOWED"
            if self.kind(to) == "seq":
                helper += "_seq"
            return R(f"{helper}(p, {self.conv(r, to)})", to)
        if fn == "CHECK_VERSION":
            to = self.go_of_ctype(args[0][1])
            ver = self.tr(args[1], "int")
            msg = self.tr(args[2], "string")
            node = self.tr(args[3], to)
            helper = "INVALID_VERSION_CHECK" + ("_seq" if self.kind(to) == "seq" else "")
            return R(f"{helper}(p, {self.conv(ver, 'int')}, {self.conv(msg, 'string')}, {self.conv(node, to)})", to)
        if fn in ("PyPegen_last_item", "PyPegen_first_item"):
            seq = self.tr(args[0])
            to = self.go_of_ctype(args[1][1])
            if self.kind(seq.type) != "seq":
                raise TranslateError(f"{fn} of {seq.type}")
            code = f"{fn}({seq.code})"
            if self.elem(seq.type) == to:
                return R(code, to)
            return R(self.conv(R(code, self.elem(seq.type)), to), to)
        if fn == "asdl_seq_LEN":
            seq = self.tr(args[0])
            return R(f"len({seq.code})", "int")
        if fn == "asdl_seq_GET":
            seq = self.tr(args[0])
            idx = self.tr(args[1], "int")
            return R(f"{seq.wrap(PRIMARY)}[{self.conv(idx, 'int')}]", self.elem(seq.type))
        if fn == "PyBytes_AS_STRING":
            r = self.tr(args[0])
            if r.type != "string":
                raise TranslateError(f"PyBytes_AS_STRING of {r.type}")
            return r
        if fn == "PyErr_Occurred":
            return R("PyErr_Occurred(p)", "*pyerr.Exception")
        if fn.startswith("_PyAST_"):
            go_fn = "ast.PyAST_" + fn[len("_PyAST_") :]
        else:
            go_fn = fn
        if go_fn not in self.t.funcs:
            raise TranslateError(f"no Go function {go_fn}")
        params, result = self.t.funcs[go_fn]
        params = [(pn, self.t.resolve(pt)) for pn, pt in params]
        args = self.args_of(args)
        if fn in IMPLICIT_P:
            args = [("go", "p", "*Parser")] + args
        out = []
        variadic = params and params[-1][1].startswith("...")
        fixed = params[:-1] if variadic else params
        if len(args) < len(fixed) or (not variadic and len(args) != len(fixed)):
            raise TranslateError(f"{fn}: {len(args)} arguments for {len(params)} parameters")
        for i, a in enumerate(args):
            pt = fixed[i][1] if i < len(fixed) else params[-1][1][3:]
            r = self.tr_arg(a, pt)
            out.append(self.conv(r, pt))
        return R(f"{go_fn}({', '.join(out)})", self.t.resolve(result) if result else "void")


# ---------------------------------------------------------------------------
# The generator.

HEADER = """\
// Code generated by tools/pegen_go from Grammar/python.gram of CPython {version}. DO NOT EDIT.

package parser

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/tokenizer"
)

// MAXSTACK is the deepest nesting of rule calls (CPython's MAXSTACK outside WASI).
const MAXSTACK = 6000
"""


class GoParserGenerator(ParserGenerator, GrammarVisitor):
    def __init__(self, grammar, tokens, exact_tokens, non_exact_tokens, file, types, all_tokens):
        super().__init__(grammar, set(tokens.values()), file)
        self.callmakervisitor = CCallMakerVisitor(self, exact_tokens, non_exact_tokens)
        self.types = types
        self.all_tokens = all_tokens
        self.cleanup_statements = []
        self.errors = []
        self.rule_type = None

    # Output helpers.

    def add_level(self):
        self.print("if p.Level == MAXSTACK {")
        with self.indent():
            self.print("_Pypegen_stack_overflow(p)")
        self.print("}")
        self.print("p.Level++")

    def remove_level(self):
        self.print("p.Level--")

    def add_return(self, ret_val):
        for stmt in self.cleanup_statements:
            self.print(stmt)
        self.remove_level()
        self.print(f"return {ret_val}")

    def _check_for_errors(self):
        self.print("if p.ErrorIndicator != 0 {")
        with self.indent():
            self.add_return("nil")
        self.print("}")

    def go_type(self, rule):
        if rule.is_loop() or rule.is_gather():
            return "[]any"
        if rule.type:
            return Translator(self, {}).go_of_ctype(rule.type)
        return "any"

    def to_any(self, code, typ):
        return Translator(self, {}).conv(R(code, typ), "any")

    def from_any(self, code, typ):
        return Translator(self, {}).conv(R(code, "any"), typ)

    # The file.

    def generate(self, filename):
        self.collect_rules()
        version = open(os.path.join(CPYTHON, "Include", "patchlevel.h")).read()
        version = re.search(r'PY_VERSION\s+"([^"]+)"', version).group(1)
        self.print(HEADER.format(version=version).rstrip("\n"))
        self.print()
        self.print("// The token types of Grammar/Tokens, as the tokenizer defines them.")
        self.print("const (")
        with self.indent():
            for name in self.all_tokens.values():
                self.print(f"{name} = tokenizer.{name}")
        self.print(")")
        self.print()
        self._setup_keywords()
        self._setup_soft_keywords()
        self.print()
        self.print("const (")
        with self.indent():
            for i, (rulename, rule) in enumerate(self.all_rules.items(), 1000):
                comment = " // Left-recursive" if rule.left_recursive else ""
                self.print(f"{rulename}_type = {i}{comment}")
        self.print(")")
        for rulename, rule in list(self.all_rules.items()):
            self.print()
            if rule.left_recursive:
                self.print("// Left-recursive")
            self.visit(rule)
        self._trailer()

    def _trailer(self):
        trailer = self.grammar.metas.get("trailer", "")
        starts = re.findall(r"p->start_rule == (\w+)\) \{\s*result = (\w+)_rule\(p\);", trailer)
        assert starts, "the grammar's trailer names no start rules"
        self.print()
        self.print("// _PyPegen_parse runs the parser from the start rule of p.StartRule.")
        self.print("func _PyPegen_parse(p *Parser) any {")
        with self.indent():
            self.print("// Initialize keywords")
            self.print("p.Keywords = reserved_keywords")
            self.print("p.NKeywordLists = n_keyword_lists")
            self.print("p.SoftKeywords = soft_keywords")
            self.print()
            self.print("// Run parser")
            self.print("var result any")
            for i, (mode, rule) in enumerate(starts):
                kw = "if" if i == 0 else "} else if"
                self.print(f"{kw} p.StartRule == {mode} {{")
                with self.indent():
                    self.print(f"result = {self.to_any(rule + '_rule(p)', self.go_type(self.all_rules[rule]))}")
            self.print("}")
            self.print()
            self.print("return result")
        self.print("}")

    def _setup_keywords(self):
        n_keyword_lists = len(max(self.keywords.keys(), key=len)) + 1 if self.keywords else 0
        self.print(f"const n_keyword_lists = {n_keyword_lists}")
        self.print()
        groups = {}
        for keyword_str, keyword_type in self.keywords.items():
            groups.setdefault(len(keyword_str), []).append((keyword_str, keyword_type))
        self.print("var reserved_keywords = [][]KeywordToken{")
        with self.indent():
            num_groups = max(groups) + 1 if groups else 1
            for length in range(num_groups):
                if length not in groups:
                    self.print("nil,")
                else:
                    self.print("{")
                    with self.indent():
                        for keyword_str, keyword_type in groups[length]:
                            self.print(f'{{"{keyword_str}", {keyword_type}}},')
                    self.print("},")
        self.print("}")

    def _setup_soft_keywords(self):
        self.print()
        self.print("var soft_keywords = []string{")
        with self.indent():
            for keyword in sorted(self.soft_keywords):
                self.print(f'"{keyword}",')
        self.print("}")

    # Rules.

    def _set_up_token_start_metadata_extraction(self):
        self.print("if p.Mark == p.Fill && _PyPegen_fill_token(p) < 0 {")
        with self.indent():
            self.print("p.ErrorIndicator = 1")
            self.add_return("nil")
        self.print("}")
        self.print("_start_lineno := p.Tokens[_mark].Lineno")
        self.print("_start_col_offset := p.Tokens[_mark].ColOffset")

    def _set_up_token_end_metadata_extraction(self):
        self.print("_token := _PyPegen_get_last_nonnwhitespace_token(p)")
        self.print("if _token == nil {")
        with self.indent():
            self.add_return("nil")
        self.print("}")
        self.print("_end_lineno := _token.EndLineno")
        self.print("_end_col_offset := _token.EndColOffset")

    def _memo_check(self, node, result_type):
        self.print("{")
        with self.indent():
            self.print("var _m any")
            self.print(f"if _PyPegen_is_memoized(p, {node.name}_type, &_m) != 0 {{")
            with self.indent():
                self.add_return(self.from_any("_m", result_type))
            self.print("}")
        self.print("}")

    def _set_up_rule_memoization(self, node, result_type):
        with self.indent():
            self.add_level()
            self.print(f"var _res {result_type}")
            self._memo_check(node, result_type)
            self.print("_mark := p.Mark")
            self.print("_resmark := p.Mark")
            self.print("for {")
            with self.indent():
                self.print(f"_PyPegen_update_memo(p, _mark, {node.name}_type, {self.to_any('_res', result_type)})")
                self.print("p.Mark = _mark")
                self.print(f"_raw := {node.name}_raw(p)")
                self.print("if p.ErrorIndicator != 0 {")
                with self.indent():
                    self.add_return("nil")
                self.print("}")
                self.print("if _raw == nil || p.Mark <= _resmark {")
                with self.indent():
                    self.print("break")
                self.print("}")
                self.print("_resmark = p.Mark")
                self.print("_res = _raw")
            self.print("}")
            self.print("p.Mark = _resmark")
            self.add_return("_res")
        self.print("}")
        self.print()
        self.print(f"func {node.name}_raw(p *Parser) {result_type} {{")

    def _should_memoize(self, node):
        return "memo" in node.flags and not node.left_recursive

    def _done(self, node, result_type, memoize):
        if memoize:
            self.print(f"_PyPegen_insert_memo(p, _mark, {node.name}_type, {self.to_any('_res', result_type)})")
        self.add_return("_res")

    def _handle_default_rule_body(self, node, rhs, result_type):
        memoize = self._should_memoize(node)
        with self.indent():
            self.add_level()
            self._check_for_errors()
            self.print(f"var _res {result_type}")
            if memoize:
                self._memo_check(node, result_type)
            self.print("_mark := p.Mark")
            if any(alt.action and "EXTRA" in alt.action for alt in rhs.alts):
                self._set_up_token_start_metadata_extraction()
            self.done = lambda: self._done(node, result_type, memoize)
            self.visit(rhs, is_loop=False, is_gather=node.is_gather(), rulename=node.name)
            self._done(node, result_type, memoize)

    def _handle_loop_rule_body(self, node, rhs):
        memoize = self._should_memoize(node)
        is_repeat1 = node.name.startswith("_loop1")
        with self.indent():
            self.add_level()
            self._check_for_errors()
            self.print("var _res any")
            if memoize:
                self._memo_check(node, "[]any")
            self.print("_mark := p.Mark")
            if memoize:
                self.print("_start_mark := p.Mark")
            self.print("var _children []any")
            if any(alt.action and "EXTRA" in alt.action for alt in rhs.alts):
                self._set_up_token_start_metadata_extraction()
            self.visit(rhs, is_loop=True, is_gather=node.is_gather(), rulename=node.name)
            if is_repeat1:
                self.print("if len(_children) == 0 || p.ErrorIndicator != 0 {")
                with self.indent():
                    self.add_return("nil")
                self.print("}")
            self.print("_seq := make([]any, len(_children))")
            self.print("copy(_seq, _children)")
            if memoize and node.name:
                self.print(f"_PyPegen_insert_memo(p, _start_mark, {node.name}_type, _seq)")
            self.add_return("_seq")

    def visit_Rule(self, node):
        is_loop = node.is_loop()
        rhs = node.flatten()
        result_type = self.go_type(node)
        self.rule_type = result_type
        for line in str(node).splitlines():
            self.print(f"// {line}")
        self.print(f"func {node.name}_rule(p *Parser) {result_type} {{")
        if node.left_recursive and node.leader:
            self._set_up_rule_memoization(node, result_type)
        if node.name.endswith("without_invalid"):
            with self.indent():
                self.print("_prev_call_invalid := p.CallInvalidRules")
                self.print("p.CallInvalidRules = 0")
                self.cleanup_statements.append("p.CallInvalidRules = _prev_call_invalid")
        if is_loop:
            self._handle_loop_rule_body(node, rhs)
        else:
            self._handle_default_rule_body(node, rhs, result_type)
        if node.name.endswith("without_invalid"):
            self.cleanup_statements.pop()
        self.print("}")

    # Items.

    def func_type(self, fn):
        """The Go result type of a function called by an item."""
        if fn.endswith("_rule"):
            return self.go_type(self.all_rules[fn[: -len("_rule")]])
        if fn not in self.types.funcs:
            raise TranslateError(f"no Go function {fn}")
        return self.types.resolve(self.types.funcs[fn][1])

    def go_item(self, item):
        """Returns (kind, name, code, type) for an item of an alternative.

        kind is "cut", "lookahead", "opt" or "plain"; name is the deduplicated
        variable name, and type the variable's Go type.
        """
        call = self.callmakervisitor.generate_call(item)
        name = call.assigned_variable
        if name:
            name = self.dedupe(name)
        if call.nodetype == NodeTypes.CUT_OPERATOR:
            return ("cut", name, "", "int")
        fn = call.function
        args = []
        for a in call.arguments:
            a = str(a)
            m = re.match(r"(\w+)\(", a)
            if fn == "_PyPegen_expect_forced_result" and m:
                a = self.to_any(a, self.func_type(m.group(1)))
            args.append(a)
        code = f"{fn}({', '.join(args)})" if call.arguments else fn
        if fn.startswith("_PyPegen_lookahead"):
            return ("lookahead", None, code, "int")
        typ = self.func_type(fn)
        if call.assigned_variable_type:
            to = Translator(self, {}).go_of_ctype(call.assigned_variable_type)
            code = Translator(self, {}).conv(R(code, typ), to)
            typ = to
        return ("opt" if call.force_true else "plain", name, code, typ)

    def visit_Rhs(self, node, is_loop, is_gather, rulename):
        if is_loop:
            assert len(node.alts) == 1
        for alt in node.alts:
            self.visit(alt, is_loop=is_loop, is_gather=is_gather, rulename=rulename)

    def translate_action(self, alt, items, want):
        vars = {name: typ for kind, name, code, typ in items if name}
        tr = Translator(self, vars)
        try:
            r = tr.tr(CExprParser(alt.action).parse(), want)
            return tr.conv(r, want)
        except TranslateError as e:
            self.errors.append(f"{alt.action}: {e}")
            return "nil /* untranslated */"

    def default_action(self, is_gather, items, want):
        names = [(name, typ) for kind, name, code, typ in items if name]
        tr = Translator(self, dict(names))
        if len(names) > 1:
            if is_gather:
                assert len(names) == 2
                (e, et), (s, st) = names
                return tr.conv(
                    R(f"_PyPegen_seq_insert_in_front(p, {tr.conv(R(e, et), 'any')}, {s})", "[]any"), want
                )
            return tr.conv(R(f"_PyPegen_dummy_name(p, {', '.join(n for n, _ in names)})", "any"), want)
        name, typ = names[0]
        return tr.conv(R(name, typ), want)

    def emit_chain(self, items, used, body):
        """Emits the items of an alternative as nested conditions around body."""
        depth = 0
        for kind, name, code, typ in items:
            if kind == "cut":
                self.print("_cut_var = 1")
                continue
            if kind == "lookahead":
                self.print(f"if {code} != 0 {{")
            elif kind == "opt":
                lhs = f"{name} :=" if name in used else "_ ="
                self.print(f"if {lhs} {code}; p.ErrorIndicator == 0 {{")
            else:
                self.print(f"if {name} := {code}; {name} != nil {{")
            self.level += 1
            depth += 1
        body()
        for _ in range(depth):
            self.level -= 1
            self.print("}")

    def used_names(self, alt, items, action_code):
        names = set(re.findall(r"\b\w+\b", action_code))
        return {name for kind, name, code, typ in items if name and name in names}

    def visit_Alt(self, node, is_loop, is_gather, rulename):
        if len(node.items) == 1 and str(node.items[0]).startswith("invalid_"):
            self.print(f"if p.CallInvalidRules != 0 {{ // {node}")
        else:
            self.print(f"{{ // {node}")
        with self.indent():
            self._check_for_errors()
            with self.local_variable_context():
                items = [self.go_item(item) for item in node.items]
            has_cut = any(kind == "cut" for kind, *_ in items)
            if has_cut:
                self.print("var _cut_var int")
            want = "any" if is_loop else self.rule_type
            if node.action:
                action = self.translate_action(node, items, want)
            else:
                action = self.default_action(is_gather, items, want)
            used = self.used_names(node, items, action)
            extra = bool(node.action and "EXTRA" in node.action)

            def body():
                if extra:
                    self._set_up_token_end_metadata_extraction()
                self.print(f"_res = {action}")
                if node.action:
                    self.print("if (_res == nil || p.ErrorIndicator != 0) && PyErr_Occurred(p) != nil {")
                    with self.indent():
                        self.print("p.ErrorIndicator = 1")
                        self.add_return("nil")
                    self.print("}")
                if is_loop:
                    self.print("_children = append(_children, _res)")
                    self.print("_mark = p.Mark")
                    self.print("continue")
                else:
                    self.done()

            if is_loop:
                self.print("for {")
                with self.indent():
                    self.emit_chain(items, used, body)
                    self.print("break")
                self.print("}")
            else:
                self.emit_chain(items, used, body)
            self.print("p.Mark = _mark")
            if has_cut:
                self.print("if _cut_var != 0 {")
                with self.indent():
                    self.add_return("nil")
                self.print("}")
        self.print("}")


def main():
    grammar_file = os.path.join(CPYTHON, "Grammar", "python.gram")
    tokens_file = os.path.join(CPYTHON, "Grammar", "Tokens")
    grammar, _, _ = build_parser(grammar_file)
    with open(tokens_file) as f:
        all_tokens, exact_tokens, non_exact_tokens = generate_token_definitions(f)

    types = GoTypes()
    types.load(os.path.join(ROOT, "internal", "ast", "zast.go"), "ast")
    types.load(os.path.join(ROOT, "internal", "ast", "ast.go"), "ast")
    pdir = os.path.join(ROOT, "internal", "parser")
    for name in sorted(os.listdir(pdir)):
        if name.endswith(".go") and not name.endswith("_test.go") and name != os.path.basename(OUT):
            types.load(os.path.join(pdir, name), "")

    with open(OUT + ".tmp", "w") as out:
        gen = GoParserGenerator(grammar, all_tokens, exact_tokens, non_exact_tokens, out, types, all_tokens)
        gen.generate(OUT)
    if gen.errors:
        os.remove(OUT + ".tmp")
        for e in gen.errors:
            print(f"untranslated action: {e}", file=sys.stderr)
        sys.exit(1)
    os.replace(OUT + ".tmp", OUT)
    subprocess.run(["gofmt", "-w", OUT], check=True)


if __name__ == "__main__":
    main()
