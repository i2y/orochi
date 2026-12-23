"""Compares the module of cryptography that is written in Go with the original, version 46.0.3.

    python3.12 -I -B scripts/cryptography/oracle.py --site DIR [name ...]             write testdata/name.out with the original (without names: all)
    python3.12 -I -B scripts/cryptography/oracle.py --site DIR --check [name ...]     compare the original with name.out
    python3.12 -I -B scripts/cryptography/oracle.py --site DIR --vectors              write testdata/vectors.json: signatures, ciphertexts and encrypted keys of the original
    python3.12 -I -B scripts/cryptography/oracle.py --site DIR --orochi BINARY        let each of the two read what the other makes

DIR is a folder that holds the packages cryptography and cffi, for the Python that runs this script. The programs make their keys themselves,
the same in every run (testdata/oraclelib.py).
"""

import argparse
import difflib
import os
import pathlib
import subprocess
import sys
import tempfile

TESTDATA = pathlib.Path(__file__).resolve().parents[2] / 'internal/cryptography/testdata'
RUN = """
import sys
sys.path[:0] = sys.argv[1].split(':')
import cryptography, runpy
assert cryptography.__version__ == '46.0.3'
del sys.argv[:2]
runpy.run_path(sys.argv[0], run_name='__main__')
"""


def run(python, paths, program, *args):
    with tempfile.TemporaryDirectory() as home:
        env = {'PATH': '/usr/bin:/bin', 'HOME': home, 'PYTHONUTF8': '1'}
        p = subprocess.run([*python, '-c', RUN, ':'.join(paths), str(program), *args], env=env, stdin=subprocess.DEVNULL, capture_output=True, timeout=250)
    if p.returncode or p.stderr:
        sys.exit(f'{program}: exit {p.returncode}\n' + p.stdout.decode()[-2000:] + p.stderr.decode()[-3000:])
    return p.stdout.decode()


def main():
    a = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    a.add_argument('--site', required=True)
    a.add_argument('--check', action='store_true')
    a.add_argument('--vectors', action='store_true')
    a.add_argument('--orochi')
    a.add_argument('names', nargs='*')
    o = a.parse_args()
    original = [sys.executable, '-I', '-B']
    paths = [str(TESTDATA), os.path.abspath(o.site)]
    vectors = TESTDATA / 'vectors.json'
    make, read = TESTDATA / 'vectors_make.py', TESTDATA / 'vectors_read.py'
    if o.vectors:
        vectors.write_text(run(original, paths, make))
    if o.orochi:
        orochi = [os.path.abspath(o.orochi), '-I', '-B']
        with tempfile.TemporaryDirectory() as folder:
            for maker, reader, name in ((original, orochi, 'orochi reads'), (orochi, original, 'the original reads')):
                f = pathlib.Path(folder, 'vectors.json')
                f.write_text(run(maker, paths if maker is original else paths[:1], make))
                print(name, run(reader, paths if reader is original else paths[:1], read, str(f)), end='')
    if o.vectors or o.orochi:
        return
    bad = 0
    for name in o.names or sorted(p.stem for p in TESTDATA.glob('*.py') if p.stem not in ('oraclelib', 'vectors_make', 'vectors_read', 'unsupported')):
        got = run(original, paths, TESTDATA / f'{name}.py')
        if got != run(original, paths, TESTDATA / f'{name}.py'):
            sys.exit(f'{name}: the output is not the same in every run')
        out = TESTDATA / f'{name}.out'
        if not o.check:
            out.write_text(got)
        elif got != out.read_text():
            bad = 1
            print(*list(difflib.unified_diff(out.read_text().splitlines(), got.splitlines(), f'{name}.out', 'the original', lineterm='', n=0))[:40], sep='\n')
        print(name, len(got.splitlines()), 'lines')
    sys.exit(bad)


if __name__ == '__main__':
    main()
