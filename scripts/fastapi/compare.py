"""Compares FastAPI applications on orochi with the same on CPython and the original pydantic-core, line by line.

    python3.14 -I -B scripts/fastapi/compare.py --site DIR [--path DIR ...] --python BINARY [--show N] [program ...]

--site is a directory with fastapi, pydantic, starlette, httpx, uvicorn, h11 and the extension module of pydantic_core for the
Python that runs this script; --path is one more, for python-multipart. BINARY is orochi, which gets the same packages
without pydantic_core, since its own is a part of it. The programs are the other files of this directory.
"""

import argparse
import difflib
import os
import pathlib
import re
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
PROGRAMS = ['params', 'bodies', 'deps', 'server']


def run(python, program, paths, home, seconds):
    env = {'PATH': '/usr/bin:/bin', 'HOME': home, 'TZ': 'UTC', 'LANG': 'en_US.UTF-8', 'PYTHONUTF8': '1', 'PYTHONHASHSEED': '0', 'PYTHONDONTWRITEBYTECODE': '1',
           'NO_COLOR': '1', 'COLUMNS': '80', 'PYTHONPATH': os.pathsep.join(paths)}
    r = subprocess.run([python, str(HERE / (program + '.py'))], env=env, cwd=home, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=seconds)
    text = r.stdout.decode('utf-8', 'backslashreplace')
    # What differs between two runs, two places and two versions of the standard library.
    for path in paths:
        text = text.replace(path + '/', 'SITE/').replace(os.path.realpath(path) + '/', 'SITE/')
    text = re.sub(r'"[^"\n]*/python3\.\d+/([\w/]+\.py)", line \d+', r'"LIB/\1"', text)
    text = re.sub(r'process \[\d+\]', 'process [N]', text)
    text = re.sub(r'127\.0\.0\.1:\d+', '127.0.0.1:N', text)
    return text.splitlines() + [f'exit status {r.returncode}']


def main():
    a = argparse.ArgumentParser()
    a.add_argument('--site', required=True)
    a.add_argument('--path', action='append', default=[])
    a.add_argument('--python', required=True)
    a.add_argument('--show', type=int, default=40)
    a.add_argument('--seconds', type=float, default=120)
    a.add_argument('programs', nargs='*', default=PROGRAMS)
    o = a.parse_args()
    site, more = os.path.abspath(o.site), [os.path.abspath(p) for p in o.path]
    different = 0
    with tempfile.TemporaryDirectory() as tmp:
        tmp = os.path.realpath(tmp)
        ours, home = os.path.join(tmp, 'site'), os.path.join(tmp, 'home')
        os.mkdir(ours)
        os.mkdir(home)
        for name in os.listdir(site):
            if not name.startswith('pydantic_core'):
                os.symlink(os.path.join(site, name), os.path.join(ours, name))
        for program in o.programs:
            want = run(sys.executable, program, [site, *more], home, o.seconds)
            got = run(os.path.abspath(o.python), program, [ours, *more], home, o.seconds)
            if want == got:
                print(f'{program}: the same, {len(want)} lines')
                continue
            different += 1
            print(f'{program}: DIFFERENT')
            for line in list(difflib.unified_diff(want, got, 'original', 'orochi', lineterm='', n=1))[:o.show]:
                print('   ', line[:300])
    return different != 0


if __name__ == '__main__':
    sys.exit(main())
