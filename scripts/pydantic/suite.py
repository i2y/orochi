"""Runs the tests of pydantic-core, Pydantic, its documentation (docs) or FastAPI under one Python and compares the state of every test with that under the original.

    python3.14 -I -B scripts/pydantic/suite.py --suite core --src SRC --path DIR --path DIR --work DIR --python BINARY [options] [file ...]

SRC holds the folders pydantic-core, pydantic and fastapi of the source distributions. The folders --path hold pytest and the packages that the tests
import; the folder standins of this script stands for the packages dirty_equals, hypothesis, inline_snapshot, pytest_benchmark,
pytest_examples, pytest_mock, pwdlib and rpds. --record writes the states of the original to WORK/SUITE.json; without it they are compared with that
file. A file is a part of the path of a test file, such as validators/test_int. Every file runs in a process of its own; when the
process ends in a test or a test takes too long, the state of the test is 'crash' or 'timeout', and the file goes on after it.
"""

import argparse
import collections
import concurrent.futures
import json
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import time

HERE = pathlib.Path(__file__).resolve().parent
Suite = collections.namedtuple('Suite', 'folder files leave_out first path', defaults=['', None])
# leave_out: files that need a type checker or an installed plugin. first: what a process runs before pytest (tests/test_plugins.py expects that a
# test before it has loaded the plugins). path: one more folder of sys.path.
SUITES = {
    'core': Suite('pydantic-core', 'tests/**/test_*.py', ()),
    'pydantic': Suite('pydantic', 'tests/**/test_*.py', ('tests/mypy/', 'tests/typechecking/', 'tests/plugin/', 'tests/test_docs.py'), 'import pydantic; pydantic.TypeAdapter(int)'),
    'docs': Suite('pydantic', 'tests/test_docs.py', (), '', HERE / 'standins/docs'),
    'fastapi': Suite('fastapi', 'tests/**/test_*.py', ()),
}
INI = """[pytest]
xfail_strict = true
filterwarnings =
    error
    ignore:path is deprecated.*:DeprecationWarning:
    ignore:datetime.datetime.utcfromtimestamp:DeprecationWarning:
    ignore:starlette.middleware.wsgi is deprecated:DeprecationWarning:
    ignore:The anyio.abc.BlockingPortal alias is deprecated:DeprecationWarning:
markers =
    skip_gc_traverse_check: skip the check of the garbage collector's view
    skip_json_schema_validation: do not check the JSON Schema
    thread_unsafe: the test needs a thread of its own
    timeout: seconds that the test may take
    benchmark: options of the package pytest_benchmark
    anyio: the test is a coroutine
"""


def stable(results):
    """The results without what differs from run to run in the ids of some parametrized tests: addresses, random UUIDs, the repr of a serializer."""
    out = {}
    for k, v in results.items():
        base = re.sub(r'SchemaSerializer\(serializer=.*definitions=\[\]\)', 'SchemaSerializer(..)', re.sub(r'0x[0-9a-f]+', '0x..', k), flags=re.S)
        base = re.sub(r"\['/[^\]]*\]", '[paths]', base)
        base = new = re.sub(r'[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}', 'uuid', base)
        n = 1
        while new in out:
            n += 1
            new = f'{base}~{n}'
        out[new] = v
    return out


def run_file(o, root, name, temp):
    """The states of the tests of one file: {id: [state, text, seconds]}."""
    results, done, started = {}, [], 0
    out, job, ini, log = (temp / f'{name.replace("/", "_")}{x}' for x in ('.jsonl', '.json', '.ini', '.log'))
    ini.write_text(INI)
    while True:
        started += 1
        out.write_text('')
        args = [name, '-c', str(ini), f'--rootdir={root}', '-q', '--no-header', '--tb=short', '-p', 'no:cacheprovider', '-p', 'pytest_mock', '-p', 'pytest_benchmark.plugin', '-p', 'pytest_examples', '-p', 'anyio.pytest_plugin', f'--basetemp={temp / (name.replace("/", "_") + ".d")}']
        if o.k:
            args += ['-k', o.k]
        suite = SUITES[o.suite]
        paths = [str(HERE / 'standins'), *([str(suite.path)] if suite.path else []), *(str(pathlib.Path(p).resolve()) for p in o.path)]
        job.write_text(json.dumps({'path': paths, 'cwd': str(root), 'out': str(out), 'done': done, 'args': args, 'long': o.long, 'first': SUITES[o.suite].first}))
        env = {'PATH': '/usr/bin:/bin', 'HOME': str(temp), 'TMPDIR': str(temp), 'TZ': 'UTC', 'PYTHONHASHSEED': '0', 'PYTHONUTF8': '1', 'PYTHONNOUSERSITE': '1', 'PYTEST_DISABLE_PLUGIN_AUTOLOAD': '1'}
        env['PYTHONPATH'] = ':'.join(paths)  # for the tests that start sys.executable
        env['PYTHONPYCACHEPREFIX'] = str(pathlib.Path(o.work).resolve() / 'pycache')
        with open(log, 'wb') as f:
            p = subprocess.Popen([o.python, str(HERE / 'suite_child.py'), str(job)], cwd=temp, env=env, stdin=subprocess.DEVNULL, stdout=f, stderr=subprocess.STDOUT)
        size, last, late = -1, time.monotonic(), False
        while p.poll() is None:
            time.sleep(0.05)
            now = out.stat().st_size
            if now != size:
                size, last = now, time.monotonic()
            elif time.monotonic() - last > o.seconds:
                late = True
                p.kill()
                p.wait()
        steps = [json.loads(line) for line in out.read_text('utf-8').splitlines() if line.endswith('}')]
        current, ended = None, False
        for s in steps:
            if s['kind'] == 'collect' and s['state'] == 'failed':
                results[f'{name} (import)'] = ['failed', s['text'], 0]
            elif s['kind'] == 'collect':
                results[f'{name} (import)'] = ['skipped', s['text'], 0]
            elif s['kind'] == 'start':
                current = s['id']
                done.append(current)
            elif s['kind'] == 'step':
                old = results.get(s['id'], ['', '', 0])
                state = s['state'] if s['when'] == 'call' or s['state'] in ('failed', 'skipped') else old[0]
                results[s['id']] = [state or 'passed', old[1] + s['text'], old[2] + s['seconds']]
                if s['when'] == 'teardown':
                    current = None
            elif s['kind'] == 'end':
                ended = True
        if ended:
            return results
        tail = log.read_text('utf-8', 'replace')
        found = re.search(r'^(fatal error|panic|runtime): .*', tail, re.M)
        why = f'more than {o.seconds} s' if late else f'the process ended with {p.returncode}: {found[0] if found else tail[-300:]}'
        if current is None:
            results[f'{name} (process)'] = ['timeout' if late else 'crash', why, 0]
            return results
        results[current] = ['timeout' if late else 'crash', why, 0]
        if started >= o.restarts:
            results[f'{name} (process)'] = ['crash', f'given up after {started} processes', 0]
            return results


def short(text):
    """The first line of an error, without what differs from test to test."""
    lines = [x for x in text.strip().splitlines() if x.strip()]
    line = lines[0] if lines else ''
    if 'SchemaError' in line:
        line = 'SchemaError: ' + re.sub(r'^\W*(\w+\.)*SchemaError: ', '', lines[-1])  # the innermost one
    return re.sub(r'0x[0-9a-f]+', '0x..', line)[:160]


def main():
    a = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    a.add_argument('--suite', choices=SUITES, default='core')
    a.add_argument('--src', required=True)
    a.add_argument('--path', action='append', default=[])
    a.add_argument('--work', required=True)
    a.add_argument('--python', required=True)
    a.add_argument('--record', action='store_true')
    a.add_argument('-k', help='only tests whose names match, as with pytest')
    a.add_argument('-j', type=int, default=2, help='processes at the same time (default 2)')
    a.add_argument('--seconds', type=float, default=30, help='seconds for a test, and for the import of a file (default 30)')
    a.add_argument('--restarts', type=int, default=25)
    a.add_argument('--long', action='store_true', help='print the whole reports of the tests that differ')
    a.add_argument('--show', type=int, default=15, help='tests that differ to print for every file (default 15)')
    a.add_argument('--table', help='write the table of all tests to this file: test, state with the original, state now, reason')
    a.add_argument('files', nargs='*')
    o = a.parse_args()
    if o.suite == 'fastapi':
        o.j = 1  # some of these files make and remove the same folder
    if o.record and o.k:
        a.error('--record needs all tests of a file')
    suite = SUITES[o.suite]
    root = (pathlib.Path(o.src) / suite.folder).resolve()
    names = sorted(str(p.relative_to(root)) for p in root.glob(suite.files))
    names = [n for n in names if not n.startswith(suite.leave_out) and (not o.files or any(f in n for f in o.files))]
    if not names:
        sys.exit('no test file matches')
    reference = pathlib.Path(o.work) / f'{o.suite}.json'
    expected = json.loads(reference.read_text()) if reference.exists() else {}
    if not expected and not o.record:
        sys.exit(f'{reference} does not exist: run the original with --record')
    pathlib.Path(o.work).mkdir(parents=True, exist_ok=True)
    temp = pathlib.Path(tempfile.mkdtemp(prefix='run-', dir=o.work)).resolve()
    all_results = {}
    try:
        with concurrent.futures.ThreadPoolExecutor(o.j) as pool:
            for name, results in zip(names, pool.map(lambda n: stable(run_file(o, root, n, temp)), names)):
                all_results[name] = results
                report(o, name, results, expected.get(name, {}))
    finally:
        shutil.rmtree(temp, ignore_errors=True)
    if o.record:
        expected.update({n: {k: [v[0], short(v[1])] for k, v in r.items()} for n, r in all_results.items()})
        reference.write_text(json.dumps(expected, indent=0))
    total(o, all_results, expected)


def compare(o, results, expected):
    """The tests whose state is not the one of the original, as (id, state of the original, state now, reason)."""
    rows = []
    whole = next((v[1] for k, v in results.items() if k.endswith((' (import)', ' (process)')) and v[0] != 'skipped'), '')
    for k in {**expected, **results}:
        want, got = expected.get(k, ['no test'])[0], results.get(k, ['no test', whole, 0])
        if want != got[0] and not (o.k and got[0] == 'no test'):
            rows.append((k, want, got[0], got[1]))
    return rows


def report(o, name, results, expected):
    if o.record:
        count = collections.Counter(v[0] for v in results.values())
        print(name, dict(count), flush=True)
        for k, v in results.items():
            if v[0] not in ('passed', 'skipped', 'xfailed'):
                print(f'  {v[0]} {k}\n    {v[1] if o.long else short(v[1])}')
        return
    rows = compare(o, results, expected)
    if o.k:
        expected = {k: v for k, v in expected.items() if k in results}
    good = sum(v[0] == 'passed' for v in expected.values())
    same = sum(v[0] == 'passed' and expected.get(k, [''])[0] == 'passed' for k, v in results.items())
    print(f'{name}: {same} of {good} pass' + (f', {len(rows)} differ' if rows else ''), flush=True)
    if o.files:
        for k, want, got, why in rows[: o.show]:
            print(f'  {got} (original: {want}) {k.removeprefix(name + "::")}\n    {why if o.long else short(why)}')
        if len(rows) > o.show:
            print(f'  ... and {len(rows) - o.show} more (--show N)')


def total(o, all_results, expected):
    if o.record:
        print('all:', dict(collections.Counter(v[0] for r in all_results.values() for v in r.values())))
        return
    if o.k:
        expected = {n: {k: v for k, v in expected.get(n, {}).items() if k in r} for n, r in all_results.items()}
    rows = [(n, *row) for n, r in all_results.items() for row in compare(o, r, expected.get(n, {}))]
    good = sum(v[0] == 'passed' for n in all_results for v in expected.get(n, {}).values())
    same = sum(v[0] == 'passed' and expected.get(n, {}).get(k, [''])[0] == 'passed' for n, r in all_results.items() for k, v in r.items())
    print(f'\nall: {same} of the {good} tests that pass with the original; {len(rows)} tests differ')
    for why, n in collections.Counter(f'{got}: {short(text)}' for _, _, _, got, text in rows).most_common(25):
        print(f'  {n:5} {why}')
    if o.table:
        with open(o.table, 'w', encoding='utf-8') as f:
            for n, r in all_results.items():
                old = expected.get(n, {})
                for k in {**old, **r}:
                    got = r.get(k, ['no test', '', 0])
                    f.write('\t'.join([k.encode('unicode_escape').decode(), old.get(k, ['no test'])[0], got[0], short(got[1]) if got[0] != old.get(k, [''])[0] else '']) + '\n')


if __name__ == '__main__':
    main()
