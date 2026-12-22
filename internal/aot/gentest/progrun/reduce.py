"""Makes smaller variants of a program: reads a request from sys.argv[1], a
JSON file with the source and a list of sets of edits, or no list, and writes
to sys.argv[2] the edits that the source has (their descriptions, those that
remove most first) or the sources with each set applied."""

import ast
import json
import sys


def number(tree):
    """Gives each node its index in a walk; the indexes of a source are the
    same at each parse."""
    nodes = list(ast.walk(tree))
    for i, node in enumerate(nodes):
        node.index = i
    return nodes


BLOCKS = ("body", "orelse", "finalbody", "handlers", "cases")


def size(node):
    return sum(1 for _ in ast.walk(node))


def edits(tree):
    """The edits, each (gain, [kind, index of a node, ...])."""
    nodes = number(tree)
    out = []
    # The step and the test of a while loop stay, so that it ends.
    fixed = set()
    for node in nodes:
        if isinstance(node, ast.While) and isinstance(node.body[0], ast.AugAssign) and isinstance(node.test, ast.Compare):
            fixed.update(n.index for part in (node.test, node.body[0]) for n in ast.walk(part))
    for node in nodes:
        i = node.index
        if i in fixed:
            continue
        for field in BLOCKS:
            block = getattr(node, field, None)
            if not isinstance(block, list) or not block:
                continue
            n = len(block)
            sizes = [size(s) for s in block]
            step = n
            while step >= 1:
                for start in range(0, n, step):
                    stop = min(n, start + step)
                    if step == 1 and isinstance(block[start], ast.Pass):
                        continue
                    if start == 0 and block[0].index in fixed:
                        start = 1
                        if stop <= start:
                            continue
                    out.append((sum(sizes[start:stop]), ["remove", i, field, start, stop]))
                if step == 1:
                    break
                step = (step + 1) // 2
        if isinstance(node, (ast.If, ast.For, ast.While, ast.With, ast.Try, ast.ExceptHandler)):
            for field in BLOCKS[:3]:
                if getattr(node, field, None):
                    out.append((size(node) - sum(size(s) for s in getattr(node, field)), ["unwrap", i, field]))
        if isinstance(node, (ast.List, ast.Tuple, ast.Set)) and node.elts and isinstance(getattr(node, "ctx", ast.Load()), ast.Load):
            n = len(node.elts)
            step = max(1, n // 2)
            while True:
                for start in range(0, n, step):
                    out.append((sum(size(e) for e in node.elts[start : start + step]), ["elements", i, start, start + step]))
                if step == 1:
                    break
                step //= 2
        if isinstance(node, ast.FunctionDef):
            for k, arg in enumerate(node.args.args):
                if arg.annotation is not None:
                    out.append((1, ["unannotate", i, k]))
                used = any(isinstance(m, ast.Name) and m.id == arg.arg for s in node.body for m in ast.walk(s))
                if not used and arg.arg != "self" and not node.args.kwonlyargs:
                    out.append((3, ["parameter", i, node.name, k, arg.arg]))
            if node.returns is not None:
                out.append((1, ["unannotate", i, -1]))
        if isinstance(node, ast.expr) and isinstance(getattr(node, "ctx", ast.Load()), ast.Load):
            if isinstance(node, ast.Constant):
                v = node.value
                if type(v) is int and v not in (0, 1, 2):
                    for w in (1, 2, v // 2):
                        if w != v:
                            out.append((0.1 if w < 3 else 0.05, ["constant", i, w]))
                elif type(v) is str and v:
                    out.append((0.1, ["constant", i, ""]))
                elif type(v) is float and v not in (0.0, 1.5):
                    out.append((0.1, ["constant", i, 1.5]))
                continue
            weight = size(node)
            for child in ast.walk(node):
                if child is not node and isinstance(child, ast.expr) and isinstance(getattr(child, "ctx", ast.Load()), ast.Load) and size(child) > 1:
                    if child in list(ast.iter_child_nodes(node)):
                        out.append((weight - size(child), ["child", i, child.index]))
            if weight > 2 or isinstance(node, ast.Name):
                for value in (1, 1.5, None):
                    out.append(((weight - 1) * 0.99 if weight > 2 else 0.01, ["constant", i, value]))
    out.sort(key=lambda e: -e[0])
    return [e[1] for e in out]


class Apply(ast.NodeTransformer):
    def __init__(self, chosen, nodes):
        self.remove = {}
        self.replace = {}
        self.elements = {}
        self.unwrap = {}
        self.args = {}
        self.notes = set()
        for kind, i, *rest in chosen:
            if kind == "remove":
                field, start, stop = rest
                self.remove.setdefault((i, field), set()).update(range(start, stop))
            elif kind == "constant":
                self.replace[i] = ast.Constant(rest[0])
            elif kind == "child":
                self.replace[i] = nodes[rest[0]]
            elif kind == "elements":
                self.elements.setdefault(i, set()).update(range(*rest))
            elif kind == "unwrap":
                self.unwrap[i] = rest[0]
            elif kind == "unannotate":
                self.notes.add((i, rest[0]))
            elif kind == "parameter":
                self.args.setdefault(rest[0], {})[rest[1]] = rest[2]

    def generic_visit(self, node):
        i = getattr(node, "index", None)
        if i in self.replace:
            new = self.replace.pop(i)
            return self.visit(new) if hasattr(new, "index") else new
        if isinstance(node, ast.FunctionDef):
            for k, arg in enumerate(node.args.args):
                if (i, k) in self.notes:
                    arg.annotation = None
            if (i, -1) in self.notes:
                node.returns = None
            drop = self.args.get(node.name)
            if drop:
                args, defaults = node.args.args, node.args.defaults
                pad = [None] * (len(args) - len(defaults)) + defaults
                node.args.args = [a for k, a in enumerate(args) if k not in drop]
                node.args.defaults = [d for k, d in enumerate(pad) if k not in drop and d is not None]
        if isinstance(node, ast.Call):
            name = node.func.id if isinstance(node.func, ast.Name) else node.func.attr if isinstance(node.func, ast.Attribute) else None
            drop = self.args.get(name)
            if drop:
                shift = 1 if isinstance(node.func, ast.Attribute) else 0
                node.args = [a for k, a in enumerate(node.args) if k + shift not in drop]
                node.keywords = [k for k in node.keywords if k.arg not in drop.values()]
        if i in self.elements:
            node.elts = [e for k, e in enumerate(node.elts) if k not in self.elements[i]]
        for field in BLOCKS:
            block = getattr(node, field, None)
            if isinstance(block, list) and (i, field) in self.remove:
                gone = self.remove[i, field]
                kept = [s for k, s in enumerate(block) if k not in gone]
                if not kept and field == "body" and not isinstance(node, ast.Module):
                    kept = [ast.Pass()]
                if not kept and field == "handlers" and not node.finalbody:
                    kept = block
                setattr(node, field, kept)
        super().generic_visit(node)
        if i in self.unwrap:
            return getattr(node, self.unwrap[i]) or ast.Pass()
        return node


def main():
    with open(sys.argv[1], encoding="utf-8") as f:
        request = json.load(f)
    source = request["source"]
    if request.get("sets") is None:
        tree = ast.parse(source)
        result = {"source": ast.unparse(tree) + "\n", "edits": edits(tree)}
    else:
        sources = []
        for chosen in request["sets"]:
            tree = ast.parse(source)
            nodes = number(tree)
            try:
                text = ast.unparse(ast.fix_missing_locations(Apply(chosen, nodes).visit(tree))) + "\n"
                compile(text, "reduced", "exec")
            except (SyntaxError, ValueError, TypeError, AttributeError, RecursionError):
                text = ""
            sources.append(text)
        result = {"sources": sources}
    with open(sys.argv[2], "w", encoding="utf-8") as f:
        json.dump(result, f)


main()
