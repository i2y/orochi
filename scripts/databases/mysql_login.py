"""The first and the second login of new users of a real MySQL server, with PyMySQL and aiomysql, with TLS and without. Without TLS the first login encrypts the
password with the RSA key of the server, for which the drivers need the package cryptography: CPython must have it too."""
import asyncio
import contextlib
import secrets
import ssl
import sys

import aiomysql
import pymysql
from pymysql import _auth

from common import HIDDEN, number, real, title

encrypted = []
encrypt = _auth.sha2_rsa_encrypt


def counted(*args):
    encrypted.append(len(args[2]))
    return encrypt(*args)


def logins(place, user, password, tls):
    context = ssl.create_default_context()
    context.check_hostname, context.verify_mode = False, ssl.CERT_NONE

    def sync(password):
        options = {'ssl': context} if tls else {'ssl_disabled': True}
        with pymysql.connect(host=place.host, port=place.port, user=user, password=password, connect_timeout=20, **options) as c, c.cursor() as cursor:
            cursor.execute("SHOW STATUS LIKE 'Ssl_version'")
            return c._auth_plugin_name, c._secure, cursor.fetchall()

    async def wait(password):
        c = await aiomysql.connect(host=place.host, port=place.port, user=user, password=password, connect_timeout=20, ssl=context if tls else None)
        try:
            async with c.cursor() as cursor:
                await cursor.execute("SHOW STATUS LIKE 'Ssl_version'")
                return c._auth_plugin_used, c._secure, await cursor.fetchall()
        finally:
            c.close()
    return {'PyMySQL': sync, 'aiomysql': lambda password: asyncio.run(wait(password))}


@contextlib.contextmanager
def new_user(place, plugin, password):
    name = 'drivers_' + secrets.token_hex(6)
    HIDDEN[name] = 'USER'
    with pymysql.connect(host=place.host, port=place.port, user=place.user, password=place.password, ssl={'verify_mode': 'none'}, autocommit=True) as c, c.cursor() as cursor:
        cursor.execute(f"CREATE USER {name} IDENTIFIED WITH {plugin} BY %s", (password,))
        try:
            yield name
        finally:
            cursor.execute(f'DROP USER {name}')


server = real('mysql')
if server is None:
    sys.exit('this program needs compare.py --mysql')
_auth.sha2_rsa_encrypt = aiomysql.connection._auth.sha2_rsa_encrypt = counted
for plugin in ('caching_sha2_password', 'sha256_password'):
    for tls in (False, True):
        for driver in ('PyMySQL', 'aiomysql'):
            for password in ('short', 'x' * 70, ''):
                title(f'{plugin} {"TLS" if tls else "no TLS"} {driver} password of {len(password.encode())} bytes')
                with new_user(server, plugin, password) as user:
                    login = logins(server, user, password, tls)[driver]
                    for name, p in (('wrong', 'wrong'), ('first', password), ('second', password), ('wrong again', 'wrong')):
                        encrypted.clear()
                        try:
                            result = login(p)
                        except Exception as e:
                            result = '! ' + number(e)
                        print(f'  {name}:', result, 'RSA', encrypted)
