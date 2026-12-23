"""Compares programs that use databases on orochi with the same on CPython, line by line.

    python3.15 -I -B scripts/databases/compare.py --path DIR [--path DIR ...] --python BINARY [--show N] [--key FILE] [program ...]
    python3.15 -I -B scripts/databases/compare.py --path DIR [--path DIR ...] --save DIR [program ...]                       write CPython's output
    python3 -I -B scripts/databases/compare.py --path DIR [--path DIR ...] --against DIR --python BINARY [program ...]       compare with written output

--path is a directory with packages: pymysql, aiomysql, pg8000 (with scramp, asn1crypto and dateutil), sqlobject (with
formencode and pydispatch) and sqlalchemy (without its compiled modules, so that both interpreters run the same code).
--key is a PEM file with a certificate and its RSA key, for the tests with TLS, such as Lib/test/certdata/keycert.pem of CPython's source.
BINARY is orochi. The programs are the other files of this directory; no database server is needed. With --save and --python, orochi's output is written.

With --mysql URL and --postgresql URL (mysql://user@host:port/, postgresql://user@host:port/database) the programs that can use a real server run with it:
mysql_real, pg_real, objects and alchemy_servers; alchemy_async (MySQL) and alchemy_asyncpg (PostgreSQL), which need greenlet, only when they are named. --mysql-password and --postgresql-password name files that hold the password; it is never an argument.
Each program makes a database with a name of its own and drops it at the end, so the user needs the right to do so.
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
REAL = {'TEST_MYSQL': ['mysql_real', 'objects', 'alchemy_servers'], 'TEST_POSTGRESQL': ['pg_real', 'objects', 'alchemy_servers']}
PROGRAMS = ['mysql_offline', 'mysql_client', 'mysql_async', 'pg_offline', 'pg_client', 'objects', 'alchemy_sql', 'alchemy_orm', 'alchemy_servers']


def run(python, program, paths, seconds, key, servers={}):
    with tempfile.TemporaryDirectory() as home:
        home = os.path.realpath(home)
        env = {'PATH': '/usr/bin:/bin', 'HOME': home, 'TMPDIR': home, 'TZ': 'UTC', 'LANG': 'en_US.UTF-8', 'PYTHONUTF8': '1', 'PYTHONHASHSEED': '0', 'PYTHONDONTWRITEBYTECODE': '1',
               'NO_COLOR': '1', 'PYTHONUNBUFFERED': '1', 'COLUMNS': '80', 'USER': 'somebody', 'LOGNAME': 'somebody', 'PYTHONPATH': os.pathsep.join(paths), 'TEST_KEY': key} | servers
        try:
            r = subprocess.run([python, str(HERE / (program + '.py'))], env=env, cwd=home, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=seconds)
            output, status = r.stdout, r.returncode
        except subprocess.TimeoutExpired as e:
            output, status = e.stdout or b'', 'none: too slow'
    text = output.decode('utf-8', 'backslashreplace')
    # What differs between two runs, two places and two versions of the standard library.
    text = text.replace(home, 'HOME').replace(str(HERE) + '/', '')
    for path in paths:
        text = text.replace(path + '/', 'SITE/').replace(os.path.realpath(path) + '/', 'SITE/')
    text = re.sub(r'"[^"\n]*/python3\.\d+/([\w/]+\.py)", line \d+', r'"LIB/\1"', text)
    return text.splitlines() + [f'exit status {status}']


def main():
    a = argparse.ArgumentParser()
    a.add_argument('--path', action='append', default=[])
    a.add_argument('--python')
    a.add_argument('--save')
    a.add_argument('--against')
    a.add_argument('--key', default='')
    a.add_argument('--show', type=int, default=40)
    a.add_argument('--seconds', type=float, default=300)
    for name in ('mysql', 'postgresql'):
        a.add_argument('--' + name)
        a.add_argument(f'--{name}-password')
    a.add_argument('programs', nargs='*')
    o = a.parse_args()
    if not o.python and not o.save:
        a.error('one of --python and --save is needed')
    paths = [os.path.abspath(p) for p in o.path]
    key = o.key and os.path.abspath(o.key)
    servers = {}
    for name in ('mysql', 'postgresql'):
        url, password = getattr(o, name), getattr(o, name + '_password')
        if url:
            servers |= {'TEST_' + name.upper(): url, f'TEST_{name.upper()}_PASSWORD': password and os.path.abspath(password) or ''}
    programs = o.programs or ([p for p in dict.fromkeys(sum((v for k, v in REAL.items() if k in servers), []))] if servers else PROGRAMS)
    different = 0
    for program in programs:
        if o.python:
            got = run(os.path.abspath(o.python), program, paths, o.seconds, key, servers)
        if o.against:
            want = pathlib.Path(o.against, program + '.txt').read_text('utf-8').split('\n')
        elif not (o.save and o.python):
            want = run(sys.executable, program, paths, o.seconds, key, servers)
        if o.save:
            pathlib.Path(o.save).mkdir(parents=True, exist_ok=True)
            pathlib.Path(o.save, program + '.txt').write_text('\n'.join(got if o.python else want), 'utf-8')
            continue
        if want == got:
            print(f'{program}: the same, {len(want)} lines')
            continue
        different += 1
        diff = list(difflib.unified_diff(want, got, 'cpython', 'orochi', lineterm='', n=1))
        print(f'{program}: DIFFERENT, {len(want)} lines, {len(diff)} of a diff')
        for line in diff[:o.show]:
            print('   ', line[:400])
    return different != 0


if __name__ == '__main__':
    sys.exit(main())
