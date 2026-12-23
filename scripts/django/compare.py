"""Compares a Django project on orochi with the same on CPython, line by line: the commands of manage.py, then the answers of a server.

    python3.14 -I -B scripts/django/compare.py --site DIR [--path DIR ...] [--orochi BINARY --serve BINARY] [--kinds wsgi,asgi] [--save DIR]

--site has Django, asgiref, sqlparse, pytz and legacy_cgi; --path is one more, with uvicorn and what it needs, for asgi. --orochi is
cmd/orochi and --serve is scripts/webserve, both of which have the standard library in them. CPython serves with wsgiref and uvicorn.
Without --orochi, the script writes the output of CPython only.
"""
import argparse
import difflib
import os
import pathlib
import re
import shutil
import signal
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import client  # noqa: E402

WSGIREF = '''
import sys
from wsgiref.simple_server import WSGIServer, make_server
from mysite.wsgi import application
server = make_server('127.0.0.1', 0, application)
print('listening on 127.0.0.1:%d' % server.server_port, flush=True)
server.serve_forever()
'''
UVICORN = '''
import socket, uvicorn
from mysite.asgi import application
s = socket.socket()
s.bind(('127.0.0.1', 0))
s.listen(100)
print('listening on 127.0.0.1:%d' % s.getsockname()[1], flush=True)
uvicorn.Server(uvicorn.Config(application, log_level='error', lifespan='off', server_header=False)).run(sockets=[s])
'''
COMMANDS = [
    ['check'], ['check', '--deploy'], ['makemigrations', '--check', '--dry-run'], ['showmigrations'], ['sqlmigrate', 'shop', '0001'], ['migrate'], ['migrate'],
    ['createsuperuser', '--noinput', '--username', 'boss', '--email', 'boss@b.example'], ['collectstatic', '--noinput'], ['collectstatic', '--noinput'],
    ['dumpdata', 'shop', '--indent', '1'], ['inspectdb', 'shop_book'], ['migrate', 'shop', '0001'], ['migrate', 'shop'], ['diffsettings'], ['help'], ['migrate', '--bad'], ['nothing'],
    ['shell', '-c', "import shop.models as m; b = m.Book.objects.get(slug='book-3'); print(b, repr(b.price), b.facts, b.updated); b.full_clean(); b.price = -1; b.save()"], ['test', '--noinput'],
]


def text(data, tmp):
    s = data.decode('utf-8', 'backslashreplace').replace(os.path.realpath(tmp), 'TMP').replace(tmp, 'TMP')
    s = re.sub(r'"[^"\n]*/python3\.\d+/([\w/]+\.py)", line \d+', r'"LIB/\1"', s)
    s = re.sub(r'Ran (\d+ tests?) in [\d.]+s', r'Ran \1', s)
    s = re.sub(r'"s\d+_x(\d+)"', r'"sN_x\1"', s)
    return s.splitlines()


def one(python, server, kind, paths, out):
    """The project's output with the interpreter python, and server, an argument list, for the requests."""
    with tempfile.TemporaryDirectory() as tmp:
        project = os.path.join(os.path.realpath(tmp), 'project')
        shutil.copytree(HERE / 'project', project, ignore=shutil.ignore_patterns('__pycache__'))
        data = os.path.join(os.path.realpath(tmp), 'data')
        os.makedirs(data + '/home')
        env = {'PATH': '/usr/bin:/bin', 'HOME': data + '/home', 'LANG': 'en_US.UTF-8', 'PYTHONUTF8': '1', 'PYTHONHASHSEED': '0', 'PYTHONDONTWRITEBYTECODE': '1', 'NO_COLOR': '1', 'PYTHONUNBUFFERED': '1', 'COLUMNS': '80',
               'PYTHONPATH': os.pathsep.join([project, *paths]), 'MYSITE_DATA': data, 'DJANGO_SUPERUSER_PASSWORD': 'a test value', 'DJANGO_SETTINGS_MODULE': 'mysite.settings',
               'PYTHONWARNINGS': 'ignore'}
        for command in COMMANDS if kind == 'wsgi' else [['migrate'], COMMANDS[7]]:
            r = subprocess.run([python, 'manage.py', *command], env=env, cwd=project, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=300)
            out += ['$ manage.py ' + ' '.join(command), *text(r.stdout, tmp), f'exit status {r.returncode}']
        with open(data + '/errors.txt', 'wb') as errors:
            p = subprocess.Popen([a.replace('PROJECT', project) for a in server], env=env, cwd=project, stdout=subprocess.PIPE, stderr=errors)
            try:
                line = p.stdout.readline().decode()
                if not line.startswith('listening on'):
                    out.append('the server did not start')
                    p.kill()
                else:
                    client.session(int(line.rsplit(':', 1)[1]), out)
                p.send_signal(signal.SIGTERM)
                p.wait(30)
            finally:
                if p.poll() is None:
                    p.kill()
        sys.stderr.write(''.join(l for l in open(data + '/errors.txt', encoding='utf-8', errors='replace') if ' HTTP/1.1" ' not in l)[-3000:])


def main():
    a = argparse.ArgumentParser()
    a.add_argument('--site', required=True)
    a.add_argument('--path', action='append', default=[])
    a.add_argument('--orochi')
    a.add_argument('--serve')
    a.add_argument('--threads', default='1')
    a.add_argument('--interpreters', default='1')
    a.add_argument('--kinds', default='wsgi,asgi')
    a.add_argument('--save')
    a.add_argument('--against')
    a.add_argument('--show', type=int, default=60)
    o = a.parse_args()
    paths = [os.path.abspath(p) for p in [o.site, *o.path]]
    different = 0
    for kind in o.kinds.split(','):
        outputs = {}
        if o.against:
            outputs['cpython'] = pathlib.Path(o.against, f'{kind}-cpython.txt').read_text('utf-8').split('\n')
        else:
            one(sys.executable, [sys.executable, '-c', WSGIREF if kind == 'wsgi' else UVICORN], kind, paths, outputs.setdefault('cpython', []))
        if o.orochi:
            serve = [os.path.abspath(o.serve), '-kind', kind, '-app', f'mysite.{kind}:application', '-threads', o.threads, '-interpreters', o.interpreters]
            for p in ['PROJECT', *paths]:
                serve += ['-path', p]
            one(os.path.abspath(o.orochi), serve, kind, paths, outputs.setdefault('orochi', []))
        for name, out in outputs.items():
            if o.save:
                pathlib.Path(o.save).mkdir(parents=True, exist_ok=True)
                pathlib.Path(o.save, f'{kind}-{name}.txt').write_text('\n'.join(out), 'utf-8')
        if o.orochi:
            want, got = outputs['cpython'], outputs['orochi']
            if want == got:
                print(f'{kind}: the same, {len(want)} lines')
                continue
            different = 1
            diff = list(difflib.unified_diff(want, got, 'cpython', 'orochi', lineterm='', n=1))
            print(f'{kind}: DIFFERENT, {len(diff)} lines of a diff')
            for line in diff[:o.show]:
                print('   ', line[:300])
    return different


if __name__ == '__main__':
    sys.exit(main())
