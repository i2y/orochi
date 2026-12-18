"""Generate internal/numpy/core/umath_generated.go.

The Go translation of what NumPy 2.5.5's numpy/_core/code_generators/generate_umath.py
writes into __umath_generated.c (make_arrays and make_ufuncs, through make_code), for a
build with -Ddisable-optimization=true: no SIMD targets, so each NPY_CPU_DISPATCH_CALL_XB
expands to nothing and each dispatched loop is its plain (baseline) function, and each
NPY_CPU_DISPATCH_INFO() is {"baseline()", "baseline()"}.

It imports NumPy's own generator (defdict, Ufunc, TypeDescription, the helpers) and
ufunc_docstrings (the text that generate_umath_doc.py turns into _umath_doc_generated.h),
mirrors make_arrays and make_ufuncs, and checks the mirror against generate_umath.py's own
C output before writing anything.

A loop, type resolver, data entry or indexed loop that the tables name and that
internal/numpy/core does not define (a top-level func or var) is a "not translated yet"
placeholder: notTranslatedLoop, notTranslatedTypeResolver, notTranslatedData,
notTranslatedStridedLoop. Python C-API functions used as data (PyNumber_Add, ...) are the
vm's function of the same name when internal/vm exports it.

Run from the repository root:

    env -i PATH=/usr/bin:/bin HOME=$HOME <oracle python> -I internal/numpy/tools/gen_umath.py
"""
import os
import re
import subprocess
import sys
import textwrap

sys.dont_write_bytecode = True  # third_party is shared; leave no __pycache__ there

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.normpath(os.path.join(HERE, '..', '..', '..'))
CODEGEN = os.path.join(ROOT, 'third_party', 'numpy-src', 'numpy', '_core',
                       'code_generators')
CORE = os.path.join(ROOT, 'internal', 'numpy', 'core')
VM = os.path.join(ROOT, 'internal', 'vm')
OUT = os.path.join(CORE, 'umath_generated.go')
GOFMT = '/opt/homebrew/bin/gofmt'

COMMAND = ('env -i PATH=/usr/bin:/bin HOME=$HOME '
           '$NOSIMD -I internal/numpy/tools/gen_umath.py  '
           '# NOSIMD: python of NumPy 2.5.5 built without SIMD')

sys.path.insert(0, CODEGEN)
import generate_umath as gu  # noqa: E402
import ufunc_docstrings  # noqa: E402

# NPY_CPU_DISPATCH_INFO() of every dispatch header in a build without dispatch targets
# (meson_cpu/main_config.h.in with an empty target list and an empty baseline).
DISPATCH_INFO = ('baseline()', 'baseline()')

# The identity expressions of generate_umath.py, in Go.
IDENTITY_GO = {
    gu.Zero: 'vm.PyLong_FromLong(0)',
    gu.One: 'vm.PyLong_FromLong(1)',
    gu.AllOnes: 'vm.PyLong_FromLong(-1)',
    gu.True_: 'vm.Py_True',
    gu.False_: 'vm.Py_False',
    gu.ReorderableNone: 'vm.Py_None',
    gu.MinusInfinity: 'vm.PyFloat_FromDouble(math.Inf(-1))',
}


# ---------------------------------------------------------------------------
# Names defined in Go


def go_files(d, exclude=()):
    for fn in sorted(os.listdir(d)):
        if (fn.endswith('.go') and not fn.endswith('_test.go')
                and fn not in exclude):
            yield os.path.join(d, fn)


_func_re = re.compile(r'^func\s+([A-Za-z_]\w*)\s*[\[(]', re.M)
_var_re = re.compile(r'^var\s+([A-Za-z_]\w*)\b', re.M)
_var_block_re = re.compile(r'^var\s*\(\n(.*?)^\)', re.M | re.S)
_var_block_name_re = re.compile(r'^\t([A-Za-z_]\w*(?:\s*,\s*[A-Za-z_]\w*)*)\b', re.M)


def defined_names(d, exclude=()):
    """Top-level func and var names of the Go files in d."""
    names = set()
    if not os.path.isdir(d):
        return names
    for path in go_files(d, exclude):
        with open(path, encoding='utf-8') as f:
            src = f.read()
        names.update(_func_re.findall(src))
        names.update(_var_re.findall(src))
        for block in _var_block_re.findall(src):
            for m in _var_block_name_re.findall(block):
                names.update(n.strip() for n in m.split(','))
    return names


# ---------------------------------------------------------------------------
# The mirror of make_arrays


class Arrays:
    """What make_arrays decides for one ufunc."""

    def __init__(self):
        self.functions = []  # C names, or 'NULL'
        self.data = []  # C expressions: '(void *)NULL' or '(void *)"name"'
        self.signatures = []  # 'NPY_...'
        # code2 assignments, in order: (table, index, kind, C name); kind is
        # 'loop' for <name>_functions and 'data' for <name>_data.
        self.assign = []


def mirror_make_arrays(funcdict):
    arrays = {}
    dispdict = {}
    for name in sorted(funcdict.keys()):
        uf = funcdict[name]
        a = Arrays()
        for k, t in enumerate(uf.type_descriptions):
            cfunc_alias = t.cfunc_alias or name
            cfunc_fname = None
            if t.func_data is gu.FullTypeDescr:
                tname = gu.english_upper(gu.chartoname[t.type])
                a.data.append('(void *)NULL')
                if t.out == "?":
                    cfunc_fname = f"{tname}_{t.in_}_bool_{cfunc_alias}"
                else:
                    cfunc_fname = f"{tname}_{t.in_}_{t.out}_{cfunc_alias}"
            elif isinstance(t.func_data, gu.FuncNameSuffix):
                a.data.append('(void *)NULL')
                tname = gu.english_upper(gu.chartoname[t.type])
                cfunc_fname = f"{tname}_{cfunc_alias}_{t.func_data.suffix}"
            elif t.func_data is None:
                a.data.append('(void *)NULL')
                tname = gu.english_upper(gu.chartoname[t.type])
                cfunc_fname = f"{tname}_{cfunc_alias}"
            else:
                thedict = gu.arity_lookup[uf.nin, uf.nout]
                astype = ''
                if t.astype is not None:
                    astype = f'_As_{thedict[t.astype]}'
                a.assign.append((k, 'loop', f'PyUFunc_{thedict[t.type]}{astype}'))
                if t.type == 'P':
                    a.data.append(f'(void *)"{t.func_data}"')
                else:
                    a.assign.append((k, 'data', t.func_data))
                    a.data.append('(void *)NULL')
            if cfunc_fname:
                a.functions.append(cfunc_fname)
                if t.dispatch:
                    dispdict.setdefault(t.dispatch, []).append(
                        (name, k, cfunc_fname, t.in_ + t.out))
            else:
                a.functions.append('NULL')
            for x in t.in_ + t.out:
                a.signatures.append(f'NPY_{gu.english_upper(gu.chartoname[x])}')
        a.empty = not (a.functions or a.signatures or a.data)
        arrays[name] = a
    return arrays, dispdict


def render_c_arrays(arrays, dispdict):
    """make_arrays's C text, from the mirror (to check the mirror)."""
    code1list = []
    code2list = []
    for name, a in arrays.items():
        for k, kind, cname in a.assign:
            if kind == 'loop':
                code2list.append(f'{name}_functions[{k}] = {cname};')
            else:
                code2list.append(f'{name}_data[{k}] = (void *) {cname};')
        if not a.empty:
            code1list.append(f"static PyUFuncGenericFunction {name}_functions[] = "
                             f"{{{', '.join(a.functions)}}};")
            code1list.append(f"static void * {name}_data[] = {{{', '.join(a.data)}}};")
            code1list.append(f"static const char {name}_signatures[] = "
                             f"{{{', '.join(a.signatures)}}};")
    for dname, funcs in dispdict.items():
        code2list.append(textwrap.dedent(f"""
            #include "{dname}.dispatch.h"
        """))
        for (ufunc_name, func_idx, cfunc_name, inout) in funcs:
            call_text = (f"NPY_CPU_DISPATCH_CALL_XB("
                         f"{ufunc_name}_functions[{func_idx}] = {cfunc_name});")
            text = f"""\
                NPY_CPU_DISPATCH_TRACE("{ufunc_name}", "{''.join(inout)}");
                {call_text}
            """
            code2list.append(textwrap.dedent(text))
    return "\n".join(code1list), "\n".join(code2list)


# ---------------------------------------------------------------------------
# Docstrings: the bytes of generate_umath_doc.py's C string literals


def c_literal_bytes(s):
    """The bytes of the C string literal "s" (already escaped text, may contain the
    \\"\\" splits of normalize_doc), as a C compiler with a UTF-8 execution charset
    reads it."""
    out = bytearray()
    i = 0
    n = len(s)
    hexdigits = '0123456789abcdefABCDEF'
    simple = {'n': 10, 't': 9, 'r': 13, 'a': 7, 'b': 8, 'f': 12, 'v': 11,
              '\\': 92, '"': 34, "'": 39, '?': 63}
    while i < n:
        c = s[i]
        if c == '"':
            # end of one literal: must be followed directly by the next one
            if s[i + 1] != '"':
                raise ValueError(f'unexpected quote at {i}')
            i += 2
            continue
        if c != '\\':
            if ord(c) > 0x7f:
                raise ValueError('non-ASCII character in a normalized docstring')
            out.append(ord(c))
            i += 1
            continue
        e = s[i + 1]
        i += 2
        if e in simple:
            out.append(simple[e])
        elif e == 'x':
            j = i
            while j < n and s[j] in hexdigits:
                j += 1
            v = int(s[i:j], 16)
            if v > 0xff:
                raise ValueError('hex escape sequence out of range')
            out.append(v)
            i = j
        elif e in 'uU':
            w = 4 if e == 'u' else 8
            out += chr(int(s[i:i + w], 16)).encode('utf-8')
            i += w
        elif e in '01234567':
            j = i - 1
            while j < n and j < i + 2 and s[j] in '01234567':
                j += 1
            out.append(int(s[i - 1:j], 8))
            i = j
        else:
            raise ValueError(f'unknown escape \\{e}')
    return bytes(out)


def normalize_doc(docstring):
    # generate_umath_doc.normalize_doc (that module imports ufunc_docstrings
    # relatively, so it cannot be imported as a top-level module).
    docstring = textwrap.dedent(docstring).strip()
    docstring = docstring.encode('unicode-escape').decode('ascii')
    docstring = docstring.replace(r'"', r'\"')
    docstring = docstring.replace(r"'", r"\'")
    docstring = '\\n\"\"'.join(docstring.split(r"\n"))
    return docstring


def doc_macros():
    """DOC_... name -> bytes, as _umath_doc_generated.h defines them."""
    macros = {}
    for place, string in ufunc_docstrings.docdict.items():
        cdef_name = f"DOC_{place.upper().replace('.', '_')}"
        macros[cdef_name] = c_literal_bytes(normalize_doc(string))
        if macros[cdef_name] != textwrap.dedent(string).strip().encode('utf-8'):
            print(f'note: {cdef_name}: the C literal is not the UTF-8 docstring')
    return macros


def go_string(b):
    """A Go interpreted string literal for bytes b, split after each newline."""
    parts = []
    cur = []
    i = 0
    while i < len(b):
        c = b[i]
        if c == 0x0a:
            cur.append('\\n')
            parts.append(''.join(cur))
            cur = []
            i += 1
            continue
        if c == 0x5c:
            cur.append('\\\\')
        elif c == 0x22:
            cur.append('\\"')
        elif c == 0x09:
            cur.append('\\t')
        elif c < 0x20 or c == 0x7f:
            cur.append(f'\\x{c:02x}')
        elif c < 0x80:
            cur.append(chr(c))
        else:
            # a UTF-8 sequence stays as it is; a stray byte is escaped
            ln = 2 if c >> 5 == 0b110 else 3 if c >> 4 == 0b1110 else \
                4 if c >> 3 == 0b11110 else 0
            try:
                ch = b[i:i + ln].decode('utf-8') if ln else None
            except UnicodeDecodeError:
                ch = None
            if ch is None:
                cur.append(f'\\x{c:02x}')
            else:
                cur.append(ch)
                i += ln
                continue
        i += 1
    if cur or not parts:
        parts.append(''.join(cur))
    return ' +\n'.join(f'"{p}"' for p in parts)


# ---------------------------------------------------------------------------
# Go


class Names:
    def __init__(self):
        self.core = defined_names(CORE, exclude=('umath_generated.go',))
        self.vm = {n for n in defined_names(VM) if n[:1].isupper()}
        self.placeholders = {}  # kind -> set of names

    def _ph(self, kind, helper, name):
        self.placeholders.setdefault(kind, set()).add(name)
        return f'{helper}("{name}")'

    def loop(self, name):
        if name in self.core:
            return name
        return self._ph('loop', 'notTranslatedLoop', name)

    def resolver(self, name):
        if name in self.core:
            return name
        return self._ph('resolver', 'notTranslatedTypeResolver', name)

    def data(self, name):
        if name in self.core:
            return name
        if name.startswith('Py') and name in self.vm:
            return 'vm.' + name
        return self._ph('data', 'notTranslatedData', name)

    def strided(self, name):
        if name in self.core:
            return name
        return self._ph('strided', 'notTranslatedStridedLoop', name)


def go_tables(arrays, names, used):
    out = []
    for name, a in arrays.items():
        if a.empty:
            continue
        funcs = list(a.functions)
        data = list(a.data)
        # The assignments of InitOperators's first part, in the initializers.
        for k, kind, cname in a.assign:
            if kind == 'loop':
                funcs[k] = cname
            else:
                data[k] = cname
        loop_at = {k for k, kind, _ in a.assign if kind == 'loop'}
        data_at = {k for k, kind, _ in a.assign if kind == 'data'}
        out.append(f'{name}_functions = []PyUFuncGenericFunction{{')
        for k, fn in enumerate(funcs):
            note = ''
            if k in loop_at:
                note = f' // InitOperators: {name}_functions[{k}] = {fn};'
            out.append(f'\t{"nil" if fn == "NULL" else names.loop(fn)},{note}')
        out.append('}')
        out.append(f'{name}_data = []any{{')
        for k, d in enumerate(data):
            if d == '(void *)NULL':
                out.append('\tnil,')
            elif d.startswith('(void *)"'):
                out.append(f'\t{d[len("(void *)"):]},')
            else:
                assert k in data_at
                out.append(f'\t{names.data(d)}, '
                           f'// InitOperators: {name}_data[{k}] = (void *) {d};')
        out.append('}')
        out.append(f'{name}_signatures = []byte{{')
        uf = gu.defdict[name]
        nargs = uf.nin + uf.nout
        for k in range(len(a.functions)):
            sig = a.signatures[k * nargs:(k + 1) * nargs]
            used.update(sig)
            out.append('\t' + ' '.join(f'{s},' for s in sig))
        out.append('}')
        out.append('')
    return out


def go_init_operators(funcdict, arrays, dispdict, names, docs, used):
    L = []
    L.append('func InitOperators(ts *vm.ThreadState, dictionary vm.Value) int {')
    L.append('var f, identity vm.Value')
    L.append('')
    for dname, funcs in dispdict.items():
        L.append(f'// #include "{dname}.dispatch.h"')
        for (ufunc_name, func_idx, cfunc_name, inout) in funcs:
            info = ', '.join(f'"{x}"' for x in DISPATCH_INFO)
            L.append(f'npy_cpu_dispatch_trace(ts, "{ufunc_name}", "{"".join(inout)}", '
                     f'[]string{{{info}}})')
            L.append(f'// NPY_CPU_DISPATCH_CALL_XB({ufunc_name}_functions[{func_idx}] = '
                     f'{cfunc_name}): no dispatch targets')
        L.append('')
    for name in sorted(funcdict.keys()):
        uf = funcdict[name]
        a = arrays[name]
        has_identity = uf.identity is not gu.None_
        if has_identity:
            L.append(f'identity = {IDENTITY_GO[uf.identity]}')
            L.append('if identity.IsNULL() {')
            L.append('return -1')
            L.append('}')
        else:
            L.append('identity = vm.NULL')
        ident = 'PyUFunc_IdentityValue' if has_identity else 'PyUFunc_None'
        used.add(ident)
        sig = '""' if uf.signature is None else f'"{uf.signature}"'
        doc = uf.docstring
        if doc not in docs:
            raise ValueError(f'{name}: no docstring {doc}')
        tables = ('nil, nil, nil' if a.empty else
                  f'{name}_functions, {name}_data, {name}_signatures')
        L.append('f = PyUFunc_FromFuncAndDataAndSignatureAndIdentity(ts,')
        L.append(f'{tables}, {len(uf.type_descriptions)},')
        L.append(f'{uf.nin}, {uf.nout}, {ident}, "{name}",')
        L.append(f'{doc}, 0, {sig}, identity,')
        L.append(')')
        L.append('if f.IsNULL() {')
        L.append('return -1')
        L.append('}')
        if uf.typereso is not None:
            L.append(f'vm.ObjectOf[PyUFuncObject](f).TypeResolver = '
                     f'{names.resolver(uf.typereso)}')
        for c in uf.indexed:
            typenum = f"NPY_{gu.english_upper(gu.chartoname[c])}"
            used.add(typenum)
            funcname = f"{gu.english_upper(gu.chartoname[c])}_{name}_indexed"
            # orochi: the indexed loop of a DType that is not translated
            # yet is not registered (its legacy loop is not registered
            # either, see PyUFunc_FromFuncAndDataAndSignatureAndIdentity).
            L.append(f'if translatedTypeNum({typenum}) {{')
            L.append(f'dtype := PyArray_DTypeFromTypeNum(ts, {typenum})')
            L.append(f'info := get_info_no_cast(ts, vm.ObjectOf[PyUFuncObject](f), '
                     f'dtype, {uf.nin + uf.nout})')
            L.append('if info.IsNULL() {')
            L.append('return -1')
            L.append('}')
            L.append('if vm.Is(info, vm.Py_None) {')
            L.append('vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,')
            L.append('"cannot add indexed loop to ufunc "+')
            L.append(f'"{name} with {typenum}")')
            L.append('return -1')
            L.append('}')
            L.append('if !vm.PyObject_TypeCheck(info, &PyArrayMethod_Type) {')
            L.append('vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,')
            L.append('"Not a PyArrayMethodObject in ufunc "+')
            L.append(f'"{name} with {typenum}")')
            L.append('}')
            L.append(f'vm.ObjectOf[PyArrayMethodObject](info).ContiguousIndexedLoop = '
                     f'{names.strided(funcname)}')
            L.append('// info is borrowed, no need to decref')
            L.append('}')
        if uf.no_float_errors:
            L.append('vm.ObjectOf[PyUFuncObject](f).UfuncFlags |= '
                     'UFUNC_NO_FLOATINGPOINT_ERRORS')
        L.append(f'vm.PyDict_SetItemString(ts, dictionary, "{name}", f)')
        L.append('')
    L.append('return 0')
    L.append('}')
    return L


HEADER = f'''\
// Code generated by internal/numpy/tools/gen_umath.py from NumPy 2.5.5's numpy/_core/code_generators/generate_umath.py; DO NOT EDIT.
//
// Command (from the repository root):
//
//	{COMMAND}
//
// The Go translation of __umath_generated.c (generate_umath.py's make_arrays and
// make_ufuncs) for a build with -Ddisable-optimization=true, and of the docstring
// macros of _umath_doc_generated.h (generate_umath_doc.py) that it uses.
//
// orochi:
//   - The assignments at the start of C's InitOperators (<name>_functions[k] =
//     PyUFunc_..., <name>_data[k] = (void *) f) are in the tables' initializers, each
//     marked "InitOperators:": the tables are package-level and never written, as one
//     process may initialize the module in several interpreters.
//   - No dispatch targets: NPY_CPU_DISPATCH_CALL_XB expands to nothing, so the tables
//     hold each dispatched loop's plain (baseline) function; NPY_CPU_DISPATCH_INFO()
//     is {{"baseline()", "baseline()"}}.
//   - The data of a 'P' loop (C's (void *)"name") is the Go string "name".
//   - A NULL signature is "".
//   - Names that internal/numpy/core does not define yet are "not translated yet"
//     placeholders (notTranslatedLoop, notTranslatedTypeResolver, notTranslatedData,
//     notTranslatedStridedLoop), which raise when selected.
//   - The indexed loops of DTypes that are not translated yet are not registered
//     (if translatedTypeNum(...)).

package core
'''


def main():
    funcdict = gu.defdict
    arrays, dispdict = mirror_make_arrays(funcdict)

    # The mirror must say what generate_umath.py says.
    c1, c2 = gu.make_arrays(funcdict)
    m1, m2 = render_c_arrays(arrays, dispdict)
    if (c1, c2) != (m1, m2):
        sys.exit('gen_umath: the mirror of make_arrays differs from generate_umath.py')
    for name, uf in funcdict.items():
        if uf.empty != arrays[name].empty:
            sys.exit(f'gen_umath: {name}: empty differs')
    c3 = gu.make_ufuncs(funcdict)
    if c3.count('PyUFunc_FromFuncAndDataAndSignatureAndIdentity(') != len(funcdict):
        sys.exit('gen_umath: make_ufuncs writes an unexpected number of ufuncs')
    for name, uf in funcdict.items():
        if uf.identity is not gu.None_ and uf.identity not in IDENTITY_GO:
            sys.exit(f'gen_umath: {name}: no Go for identity {uf.identity!r}')

    docs = doc_macros()
    names = Names()
    used = set()
    tables = go_tables(arrays, names, used)
    init = go_init_operators(funcdict, arrays, dispdict, names, docs, used)

    src = [HEADER]
    imports = ['"github.com/i2y/orochi/internal/vm"']
    if any(uf.identity == gu.MinusInfinity for uf in funcdict.values()):
        imports[:0] = ['"math"', '']
    src.append('import (\n' + '\n'.join(imports) + '\n)\n')
    src.append('var (')
    src.extend(tables)
    src.append(')\n')
    src.extend(init)
    src.append('')
    src.append('// The docstrings (_umath_doc_generated.h).')
    src.append('const (')
    for name in sorted(funcdict.keys()):
        d = funcdict[name].docstring
        src.append(f'{d} = {go_string(docs[d])}')
    src.append(')')
    text = '\n'.join(src) + '\n'

    res = subprocess.run([GOFMT], input=text.encode('utf-8'),
                         capture_output=True)
    if res.returncode != 0:
        sys.stderr.write(res.stderr.decode())
        sys.exit('gen_umath: gofmt failed')
    with open(OUT, 'wb') as f:
        f.write(res.stdout)

    # A summary for whoever runs it.
    ph = names.placeholders
    print(f'wrote {os.path.relpath(OUT, ROOT)}: {len(funcdict)} ufuncs, '
          f'{sum(len(u.type_descriptions) for u in funcdict.values())} loops')
    for kind in ('loop', 'resolver', 'data', 'strided'):
        print(f'placeholders ({kind}): {len(ph.get(kind, ()))}')
    if os.environ.get('GEN_UMATH_VERBOSE'):
        for kind in ('loop', 'resolver', 'data', 'strided'):
            for n in sorted(ph.get(kind, ())):
                print(f'  {kind} {n}')


if __name__ == '__main__':
    main()
