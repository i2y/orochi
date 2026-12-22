"""The part of the package pytest_examples that runs the examples of docstrings and Markdown files and checks their '#> ' comments; it does not lint or format."""

import ast
import io
import pathlib
import re
import types
from contextlib import redirect_stdout

import pytest

_FENCE = re.compile(r'^(?P<indent>[ \t]*)```(?P<prefix>[^\n`]*)\n(?P<source>.*?)^(?P=indent)```[ \t]*$', re.M | re.S)


class CodeExample:
    def __init__(self, path, line, prefix, source, group=None):
        self.path, self.start_line, self.prefix, self.source, self.group = path, line, prefix, source, group

    def __str__(self):
        return f'{self.path.name}:{self.start_line}'

    def prefix_tags(self):
        return set(self.prefix.split(' ', 1)[0].split('{', 1)[0].split())

    def prefix_settings(self):
        return dict(re.findall(r'([\w-]+)\s*=\s*"(.*?)"', self.prefix))

    def in_py_file(self):
        return self.path.suffix == '.py'


def find_examples(*paths, skip=False):
    if skip:
        return
    for path in map(pathlib.Path, paths):
        for file in [path] if path.is_file() else sorted(p for p in path.rglob('*') if p.suffix in ('.py', '.md')):
            text = file.read_text('utf-8')
            for m in _FENCE.finditer(text):
                if m['prefix'].lower().startswith(('py', '{.py')):
                    indent = m['indent']
                    lines = [line.removeprefix(indent) for line in m['source'].splitlines(True)]
                    yield CodeExample(file, text.count('\n', 0, m.start()) + 1, m['prefix'], ''.join(lines))


def _expected(source):
    out = []
    lines = source.splitlines()
    i = 0
    while i < len(lines):
        line = lines[i].strip()
        if line.startswith('#> '):
            out.append(line[3:])
        elif line == '#>':
            out.append('')
        elif line in ('"""', "'''") and i and not lines[i - 1].strip().endswith((line, '=')):
            # The output of more than one line stands in a string after the call.
            end = next((k for k in range(i + 1, len(lines)) if lines[k].strip() == line), None)
            if end is not None:
                indent = len(lines[i]) - len(lines[i].lstrip())
                out += [x[indent:] for x in lines[i + 1 : end]]
                i = end
        i += 1
    return '\n'.join(out)


def _words(text):
    # The package formats long values: white space and commas before a closing bracket are not compared.
    return re.sub(r',(?=[)\]}])', '', re.sub(r'\s+', '', text))


class EvalExample:
    update_examples = False

    print_callback = None

    def __init__(self):
        self.config = types.SimpleNamespace(ruff_ignore=[])

    def set_config(self, **options):
        vars(self.config).update(options)

    def lint(self, example):
        ast.parse(example.source)

    lint_ruff = lint_black = format = lint

    def run(self, example, *, module_globals=None, rewrite_assertions=True, call=None):
        # Lines keep the numbers that they have in the file.
        code = compile('\n' * example.start_line + example.source, str(example.path), 'exec')
        module = types.ModuleType('__main__')
        module.__dict__.update(module_globals or {})
        exec(code, module.__dict__)
        return module.__dict__

    def run_print_check(self, example, *, module_globals=None, rewrite_assertions=True, call=None):
        out = io.StringIO()
        with redirect_stdout(out):
            result = self.run(example, module_globals=module_globals)
        printed = out.getvalue()
        if self.print_callback is not None:
            printed = self.print_callback(printed)
        assert _words(printed) == _words(_expected(example.source))
        return result


@pytest.fixture
def eval_example():
    return EvalExample()
