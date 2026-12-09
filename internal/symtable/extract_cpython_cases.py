"""Extract small source snippets from CPython's test suite for TestEdgeCases.

This is intentionally heuristic: it understands string constants, concatenation,
and textwrap.dedent around them, plus assignments to simple names. It extracts
strings passed to compile(), exec(), eval(), symtable.symtable(), and the
syntax-error helpers used in the listed test files. The output is JSON:
[{"name": ..., "source": ...}, ...].
"""

import ast
import doctest
import json
import pathlib
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2] / "third_party" / "cpython-src" / "Lib" / "test"
FILES = [
    "test_symtable.py",
    "test_syntax.py",
    "test_scope.py",
    "test_type_params.py",
    "test_type_annotations.py",
    "test_named_expressions.py",
]


def call_name(func):
    parts = []
    while isinstance(func, ast.Attribute):
        parts.append(func.attr)
        func = func.value
    if isinstance(func, ast.Name):
        parts.append(func.id)
    return ".".join(reversed(parts))


def evaluator(env):
    def ev(node):
        if isinstance(node, ast.Constant) and isinstance(node.value, str):
            return node.value
        if isinstance(node, ast.Name):
            return env.get(node.id)
        if isinstance(node, ast.BinOp) and isinstance(node.op, ast.Add):
            a = ev(node.left)
            b = ev(node.right)
            if a is not None and b is not None:
                return a + b
            # Table-driven tests often write "prelude + static_source" where
            # prelude is a loop variable. The unprefixed static source is still
            # a useful independent edge case.
            return a if a is not None else b
        if isinstance(node, ast.Call):
            name = call_name(node.func)
            if name in {"textwrap.dedent", "dedent", "inspect.cleandoc", "cleandoc"} and node.args:
                inner = ev(node.args[0])
                if inner is not None:
                    import textwrap
                    return textwrap.dedent(inner) if name.endswith("dedent") or name == "dedent" else inner
        if isinstance(node, ast.JoinedStr):
            # Only static f-strings, which occur in a few table-driven tests.
            out = []
            for part in node.values:
                if isinstance(part, ast.Constant) and isinstance(part.value, str):
                    out.append(part.value)
                else:
                    return None
            return "".join(out)
        return None
    return ev


interesting = {
    "compile", "exec", "eval", "symtable.symtable",
    "self.check_syntax_error", "check_syntax_error",
    "self._check_syntax_error", "_check_syntax_error",
    "self.assertCompileRaises", "assertCompileRaises",
}


def extract_file(path):
    text = path.read_text(encoding="utf-8")
    tree = ast.parse(text)
    env = {}
    found = []

    # Simple module-level assignments first. Class constants are picked up in a
    # second, full walk below.
    ev = evaluator(env)
    for node in tree.body:
        if isinstance(node, (ast.Assign, ast.AnnAssign)):
            value = node.value if isinstance(node, ast.Assign) else node.value
            s = ev(value) if value is not None else None
            if s is not None:
                targets = node.targets if isinstance(node, ast.Assign) else [node.target]
                for target in targets:
                    if isinstance(target, ast.Name):
                        env[target.id] = s

    ev = evaluator(env)

    # test_syntax.py keeps most of its small error-producing programs in
    # doctests. Keep only examples that survive parsing; parser-only errors
    # cannot exercise the future/symtable stage anyway.
    try:
        module_doc = ast.get_docstring(tree, clean=False) or ""
        for example in doctest.DocTestParser().get_examples(module_doc):
            try:
                ast.parse(example.source)
            except SyntaxError:
                continue
            found.append((example.lineno + 1, example.source))

    except ValueError:
        pass

    def tuple_table_cases(node):
        # Many scope/syntax tests use cases = [(label, ..., source), ...].
        # Pick the longest parseable string in each tuple; prose expected-error
        # strings generally do not parse as a module.
        if not isinstance(node.value, (ast.List, ast.Tuple)):
            return
        for elt in node.value.elts:
            if not isinstance(elt, (ast.Tuple, ast.List)):
                continue
            strings = []
            for item in elt.elts:
                value = ev(item)
                if value is not None:
                    strings.append(value)
            parseable = []
            for value in strings:
                try:
                    ast.parse(value)
                except SyntaxError:
                    continue
                parseable.append(value)
            if parseable:
                found.append((node.lineno, max(parseable, key=len)))

    for node in ast.walk(tree):
        if isinstance(node, (ast.Assign, ast.AnnAssign)):
            tuple_table_cases(node)
            value = node.value if isinstance(node, ast.Assign) else node.value
            s = ev(value) if value is not None else None
            if s is not None:
                targets = node.targets if isinstance(node, ast.Assign) else [node.target]
                for target in targets:
                    if isinstance(target, ast.Name):
                        env[target.id] = s
        if isinstance(node, ast.Call) and call_name(node.func) in interesting and node.args:
            argno = 0
            # test.support.check_syntax_error takes the test object first.
            if call_name(node.func).endswith("check_syntax_error") and len(node.args) > 1:
                argno = 1
            s = ev(node.args[argno])
            if s is not None:
                found.append((node.lineno, s))
    return found


def main():
    cases = []
    seen = set()
    for filename in FILES:
        path = ROOT / filename
        for lineno, source in extract_file(path):
            if len(source) > 6000:
                continue
            key = source
            if key in seen:
                continue
            seen.add(key)
            cases.append({"name": f"{filename}:{lineno}", "source": source})

    future_dir = ROOT / "test_future_stmt"
    if future_dir.is_dir():
        for path in sorted(future_dir.glob("*.py")):
            if path.name == "__init__.py":
                continue
            source = path.read_text(encoding="utf-8")
            if source not in seen and len(source) <= 6000:
                seen.add(source)
                cases.append({"name": "test_future_stmt/" + path.name, "source": source})

    print(json.dumps(cases, indent=2))


if __name__ == "__main__":
    main()
