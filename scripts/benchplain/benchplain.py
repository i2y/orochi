"""Writes bench/compiled/plain: the programs of bench/compiled without any
annotation, so that both forms of a program do the same work.

    python3 scripts/benchplain/benchplain.py [-check] [bench/compiled]

-check writes nothing and names the files that are not up to date.
"""

import ast
import os
import sys


def plain(source):
    """Returns source without its annotations; the rest of the text is
    unchanged. The fields of a dataclass need annotations: they get
    object, which says nothing."""
    lines = source.split("\n")
    starts = [0]
    for line in lines:
        starts.append(starts[-1] + len(line.encode()) + 1)
    data = source.encode()

    def offset(line, column):
        return starts[line - 1] + column

    def end(node):
        return offset(node.end_lineno, node.end_col_offset)

    def start(node):
        return offset(node.lineno, node.col_offset)

    cuts = []  # (start, end, replacement)
    imports = {}
    used = set()

    def visit(node, fields):
        if isinstance(node, ast.AnnAssign):
            if fields:
                cuts.append((start(node.annotation), end(node.annotation), b"object"))
            elif node.value is None:
                cuts.append((offset(node.lineno, 0), offset(node.end_lineno + 1, 0), b""))
            else:
                cuts.append((end(node.target), end(node.annotation), b""))
            node = ast.Tuple([node.target] + ([node.value] if node.value else []))
        elif isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            if node.returns is not None:
                arrow = data.rindex(b"->", 0, start(node.returns))
                cuts.append((len(data[:arrow].rstrip()), end(node.returns), b""))
                node.returns = None
        elif isinstance(node, ast.arg) and node.annotation is not None:
            cuts.append((start(node) + len(node.arg.encode()), end(node.annotation), b""))
            node.annotation = None
        elif isinstance(node, ast.ImportFrom):
            for alias in node.names:
                imports[alias.asname or alias.name] = node
        elif isinstance(node, ast.Name):
            used.add(node.id)
        dataclass = isinstance(node, ast.ClassDef) and any("dataclass" in ast.unparse(d) for d in node.decorator_list)
        for child in ast.iter_child_nodes(node):
            visit(child, dataclass)

    visit(ast.parse(source), False)
    # The imports that only annotations used.
    for node in set(imports.values()):
        if not any((alias.asname or alias.name) in used for alias in node.names):
            cuts.append((offset(node.lineno, 0), offset(node.end_lineno + 1, 0), b""))
    for first, last, text in sorted(cuts, reverse=True):
        data = data[:first] + text + data[last:]
    return data.decode()


def main(args):
    check = args[:1] == ["-check"]
    if check:
        del args[0]
    root = args[0] if args else os.path.join("bench", "compiled")
    names = sorted(name for name in os.listdir(root) if name.endswith(".py"))
    out = os.path.join(root, "plain")
    os.makedirs(out, exist_ok=True)
    stale = [name for name in os.listdir(out) if name.endswith(".py") and name not in names]
    for name in names:
        with open(os.path.join(root, name), encoding="utf-8", newline="") as f:
            text = plain(f.read())
        path = os.path.join(out, name)
        if check:
            try:
                with open(path, encoding="utf-8", newline="") as f:
                    current = f.read()
            except FileNotFoundError:
                current = None
            if current != text:
                stale.append(name)
        else:
            with open(path, "w", encoding="utf-8", newline="") as f:
                f.write(text)
    for name in stale:
        print(f"{os.path.join(out, name)} is not up to date: run scripts/benchplain/benchplain.py")
    return 1 if stale else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
