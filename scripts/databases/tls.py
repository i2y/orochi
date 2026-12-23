"""The check of the server's certificate by PyMySQL, aiomysql, pg8000 and SQLAlchemy. --key is a folder: ca.pem and other.pem are two authorities; good.pem (localhost and
127.0.0.1), name.pem (db.example.com), expired.pem and future.pem are certificates of the first one with their keys."""
import asyncio
import os
import ssl
import sys

import aiomysql
import pg8000.dbapi
import pg8000.native
import pymysql
import sqlalchemy as sa

import mysqlserver
import pgserver
from common import title

CERTS = os.environ['TEST_KEY']
if not os.path.isdir(CERTS):
    sys.exit('this program needs compare.py --key FOLDER')


def attempt(name, f):
    try:
        result = f()
    except Exception as e:
        result = f'! {type(e).__module__}.{type(e).__qualname__}: {e}'
        while e := e.__cause__ or e.__context__:
            result += f'\n      from {type(e).__qualname__}'
    print(f'  {name}: {result}'.replace(CERTS, 'CERTS').replace(str(server.port), 'PORT'))


def mysql(**options):
    with pymysql.connect(**{'host': '127.0.0.1', 'port': server.port, 'user': 'app', 'password': 'secret'} | options) as c, c.cursor() as cursor:
        cursor.execute('SELECT 1')
        return c._secure, cursor.fetchall()


def asyncmysql(context, host):
    async def go():
        c = await aiomysql.connect(host=host, port=server.port, user='app', password='secret', ssl=context)
        c.close()
        return c._secure
    return asyncio.run(go())


def native(host='127.0.0.1', **options):
    with pg8000.native.Connection('app', host=host, port=server.port, password='secret', **options) as c:
        return isinstance(c._usock, ssl.SSLSocket), c.run('SELECT 1')


def dbapi(host, context):
    c = pg8000.dbapi.connect('app', host=host, port=server.port, password='secret', ssl_context=context)
    c.close()
    return 'connected'


def engine(url, **options):
    e = sa.create_engine(url, connect_args=options)
    with e.connect() as c:
        result = c.connection.driver_connection is not None
    e.dispose()
    return result


def context(ca):
    return ssl.create_default_context(cafile=f'{CERTS}/{ca}.pem')


for certificate in ('good', 'name', 'expired', 'future'):
    title(f'MySQL, certificate {certificate}')
    with mysqlserver.Server(password='secret', certificate=f'{CERTS}/{certificate}.pem') as server:
        attempt('ssl_verify_cert=False', lambda: mysql(ssl_ca=f'{CERTS}/ca.pem', ssl_verify_cert=False))
        for ca in ('ca', 'other'):
            attempt(f'{ca}, chain only', lambda: mysql(ssl_ca=f'{CERTS}/{ca}.pem'))
            attempt(f'{ca}, ssl_verify_cert', lambda: mysql(ssl_ca=f'{CERTS}/{ca}.pem', ssl_verify_cert=True))
            for host in ('127.0.0.1', 'localhost'):
                attempt(f'{ca}, ssl_verify_identity, {host}', lambda: mysql(host=host, ssl_ca=f'{CERTS}/{ca}.pem', ssl_verify_cert=True, ssl_verify_identity=True))
                attempt(f'{ca}, context, {host}', lambda: mysql(host=host, ssl=context(ca)))
                attempt(f'{ca}, aiomysql, {host}', lambda: asyncmysql(context(ca), host))
        attempt('the authorities of the system', lambda: mysql(ssl=ssl.create_default_context()))
        attempt('SQLAlchemy', lambda: engine(f'mysql+pymysql://app:secret@localhost:{server.port}/', ssl_ca=f'{CERTS}/other.pem', ssl_verify_cert=True))
        attempt('no such file', lambda: mysql(ssl_ca=f'{CERTS}/none.pem'))
    title(f'PostgreSQL, certificate {certificate}')
    with pgserver.Server(password='secret', method='md5', certificate=f'{CERTS}/{certificate}.pem') as server:
        attempt('nothing given', native)
        attempt('ssl_context=True', lambda: native(ssl_context=True))
        for ca in ('ca', 'other'):
            for host in ('127.0.0.1', 'localhost'):
                attempt(f'{ca}, {host}', lambda: native(host, ssl_context=context(ca)))
                attempt(f'{ca}, dbapi, {host}', lambda: dbapi(host, context(ca)))
        attempt('the authorities of the system', lambda: native(ssl_context=ssl.create_default_context()))
        attempt('SQLAlchemy', lambda: engine(f'postgresql+pg8000://app:secret@localhost:{server.port}/main', ssl_context=context('other')))
