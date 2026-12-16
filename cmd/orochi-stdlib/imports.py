# The static analysis of orochi-stdlib, which runs in an orochi interpreter
# that the command makes. imports() returns the names of the modules that a
# Python source may import; the command keeps those that are modules of the
# standard library, or in a package of it.

import ast
from collections import deque


def _resolve(name, package, level):
    # importlib._bootstrap._resolve_name, returning None where it raises
    # ImportError: a relative import beyond the top-level package.
    bits = package.rsplit('.', level - 1)
    if len(bits) < level:
        return None
    base = bits[0]
    return f'{base}.{name}' if name else base


def _string(node):
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        return node.value
    return None


def _argument(call, position, keyword):
    if len(call.args) > position:
        return call.args[position]
    for kw in call.keywords:
        if kw.arg == keyword:
            return kw.value
    return None


def _is_name(node):
    return isinstance(node, ast.Name) and node.id == '__name__'


def _is_main(node):
    return isinstance(node, ast.Constant) and node.value == '__main__'


def _is_main_test(test):
    # __name__ == '__main__', in either order.
    if not (isinstance(test, ast.Compare) and len(test.ops) == 1 and isinstance(test.ops[0], ast.Eq)):
        return False
    left, right = test.left, test.comparators[0]
    return _is_name(left) and _is_main(right) or _is_main(left) and _is_name(right)


def _walk(tree, main):
    # ast.walk, which skips the body of every if __name__ == '__main__'
    # block, but not its else branch, unless main is true: the body runs
    # only when the module runs as __main__, never when it is imported.
    todo = deque([tree])
    while todo:
        node = todo.popleft()
        if not main and isinstance(node, ast.If) and _is_main_test(node.test):
            todo.extend(node.orelse)
            continue
        todo.extend(ast.iter_child_nodes(node))
        yield node


def imports(source, filename, module, is_package, main):
    """Return the names of the modules that source may import.

    source is the contents of filename, which is the module named module,
    a package if is_package is true. module is '' for a program's file, whose
    relative imports are its own and are not resolved. main is true for a
    file that runs as __main__: a program's file, or the module that -m runs.
    The names come from every import and from-import statement of the file,
    at module level or not, with relative imports resolved against the
    module's package; for from pkg import name, from both pkg and pkg.name,
    which the command keeps only if it is a module. They also come from the
    calls of functions named import_module (importlib.import_module) and
    __import__ whose first argument is a string constant; for a relative
    name, import_module's package must be a string constant, __package__ or
    __name__. Unless main is true, the bodies of the if __name__ ==
    '__main__' blocks are left out.
    """
    tree = ast.parse(source, filename)
    package = module if is_package else module.rpartition('.')[0]
    names = []

    def relative(name, level):
        if not level:
            return name
        if not package:
            return None
        return _resolve(name, package, level)

    for node in _walk(tree, main):
        if isinstance(node, ast.Import):
            names.extend(alias.name for alias in node.names)
        elif isinstance(node, ast.ImportFrom):
            base = relative(node.module or '', node.level)
            if base is None:
                continue
            names.append(base)
            names.extend(f'{base}.{alias.name}' for alias in node.names if alias.name != '*')
        elif isinstance(node, ast.Call):
            func = node.func
            if isinstance(func, ast.Name):
                callee = func.id
            elif isinstance(func, ast.Attribute):
                callee = func.attr
            else:
                continue
            if callee == 'import_module':
                name = _string(_argument(node, 0, 'name'))
                if not name:
                    continue
                level = len(name) - len(name.lstrip('.'))
                if level:
                    anchor = _argument(node, 1, 'package')
                    if isinstance(anchor, ast.Name) and anchor.id == '__package__':
                        anchor = package
                    elif isinstance(anchor, ast.Name) and anchor.id == '__name__':
                        anchor = module
                    else:
                        anchor = _string(anchor)
                    if not anchor:
                        continue
                    name = _resolve(name[level:], anchor, level)
                    if name is None:
                        continue
                names.append(name)
            elif callee == '__import__':
                name = _string(_argument(node, 0, 'name'))
                if name is None:
                    continue
                level = _argument(node, 4, 'level')
                if level is None:
                    level = 0
                elif isinstance(level, ast.Constant) and type(level.value) is int:
                    level = level.value
                else:
                    continue
                base = relative(name, level)
                if not base:
                    continue
                names.append(base)
                fromlist = _argument(node, 3, 'fromlist')
                if isinstance(fromlist, (ast.List, ast.Tuple)):
                    for item in fromlist.elts:
                        item = _string(item)
                        if item and item != '*':
                            names.append(f'{base}.{item}')
    return names
