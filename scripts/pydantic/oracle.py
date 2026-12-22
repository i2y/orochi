"""Writes the expected output of the programs in internal/pydantic/testdata with the original pydantic_core, or compares with it.

    python3.14 -I -B scripts/pydantic/oracle.py --site DIR [name ...]                 write name.out (without names: of all programs)
    python3.14 -I -B scripts/pydantic/oracle.py --site DIR --check [name ...]         compare the original's output with name.out
    python3.14 -I -B scripts/pydantic/oracle.py --orochi BINARY [name ...]            compare orochi's output with name.out

DIR is a folder that holds the packages pydantic_core (the version below, as an extension module for the Python that runs this script) and
typing_extensions. Every program runs twice, with other hash seeds, another time zone and another current directory; a program whose two
outputs differ is refused.
"""

import argparse
import difflib
import os
import pathlib
import subprocess
import sys
import tempfile

VERSION = '2.50.5'
TESTDATA = pathlib.Path(__file__).resolve().parents[2] / 'internal/pydantic/testdata'

# Python's switch -I makes the hash seed random and keeps the environment and the current directory out of sys.path.
RUN = """
import sys
site, folder, program, version = sys.argv[1:]
sys.path[:0] = [folder, site]
# str() of a ValidationError has links when pydantic can be imported: the programs run without it.
sys.modules['pydantic'] = None
import pydantic_core
if pydantic_core.__version__ != version:
    sys.exit(f'pydantic_core is {pydantic_core.__version__}, not {version}')
import runpy
sys.argv = [program]
runpy.run_path(program, run_name='__main__')
"""


def run(command, zone, folder, home):
    env = {'PATH': '/usr/bin:/bin', 'HOME': home, 'TZ': zone, 'PYTHONIOENCODING': 'utf-8', 'PYTHONUTF8': '1', 'PYTHONPATH': str(TESTDATA / 'site')}  # typing_extensions; -I ignores it
    p = subprocess.run(command, cwd=folder, env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=120)
    if p.returncode != 0:
        # Without the error text, a program that ends early would look like a difference only.
        return None, p.stdout.decode('utf-8', 'replace') + p.stderr.decode('utf-8', 'replace') + f'exit {p.returncode}\n'
    return p.stdout.decode('utf-8'), p.stderr.decode('utf-8', 'replace')


def main():
    a = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    a.add_argument('--site')
    a.add_argument('--check', action='store_true')
    a.add_argument('--orochi')
    a.add_argument('--lines', type=int, default=40, help='lines of a difference to print (default 40)')
    a.add_argument('names', nargs='*')
    o = a.parse_args()
    if bool(o.site) == bool(o.orochi):
        a.error('one of --site and --orochi is needed')
    names = [pathlib.Path(n).stem for n in o.names] or sorted(p.stem for p in TESTDATA.glob('*.py') if p.stem != 'oraclelib')
    bad = 0
    with tempfile.TemporaryDirectory() as other:
        for name in names:
            program, expected = TESTDATA / f'{name}.py', TESTDATA / f'{name}.out'
            if o.orochi:
                got, more = run([os.path.abspath(o.orochi), str(program)], 'UTC', str(TESTDATA), os.environ.get('HOME', other))
            else:
                command = [sys.executable, '-I', '-B', '-X', 'utf8', '-c', RUN, os.path.abspath(o.site), str(TESTDATA), str(program), VERSION]
                got, more = run(command, 'UTC', str(TESTDATA), other)
                if got is not None:
                    again, more = run(command, 'Asia/Tokyo', other, other)
                    if again != got:
                        diff = difflib.unified_diff(got.splitlines(), (again or more).splitlines(), 'first run', 'second run', lineterm='', n=0)
                        print(f'{name}: REFUSED, the output is not the same in every run', *list(diff)[: o.lines], sep='\n')
                        bad += 1
                        continue
            if got is not None and not o.orochi and 'PANIC' in got:
                print(f'{name}: REFUSED, a panic of the original is not a result', *[l for l in got.splitlines() if 'PANIC' in l], sep='\n')
                bad += 1
                continue
            if got is not None and more:
                print(f'{name}: REFUSED, it writes to the standard error', *more.splitlines()[: o.lines], sep='\n')
                bad += 1
                continue
            if got is None:
                print(f'{name}: FAILED', *more.splitlines()[-o.lines :], sep='\n')
                bad += 1
            elif o.check or o.orochi:
                want = expected.read_text('utf-8') if expected.exists() else ''
                if got == want:
                    print(f'{name}: same, {len(want.splitlines())} lines')
                else:
                    diff = list(difflib.unified_diff(want.splitlines(), got.splitlines(), 'expected', 'got', lineterm='', n=0))
                    print(f'{name}: DIFFERENT, {sum(d[0] == "-" for d in diff[2:])} of {len(want.splitlines())} lines', *diff[2 : 2 + o.lines], sep='\n')
                    bad += 1
            else:
                expected.write_text(got, 'utf-8')
                print(f'{name}: {len(got.splitlines())} lines')
    return 1 if bad else 0


if __name__ == '__main__':
    sys.exit(main())
