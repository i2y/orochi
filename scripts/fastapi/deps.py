"""Dependencies, security, routers, exceptions, middleware, background tasks, streaming, forms, files, websockets, lifespan."""
import asyncio
import contextlib
import io
import os
import tempfile
from typing import Annotated

from common import TestClient, openapi, show
from fastapi import (APIRouter, BackgroundTasks, Depends, FastAPI, File, Form, HTTPException, Request, Response, Security, UploadFile, WebSocket, WebSocketDisconnect,
                     WebSocketException)
from fastapi.encoders import jsonable_encoder
from fastapi.exception_handlers import http_exception_handler, request_validation_exception_handler
from fastapi.exceptions import RequestValidationError, ResponseValidationError
from fastapi.middleware.cors import CORSMiddleware
from fastapi.middleware.gzip import GZipMiddleware
from fastapi.responses import FileResponse, HTMLResponse, JSONResponse, RedirectResponse, StreamingResponse
from fastapi.security import (APIKeyCookie, APIKeyHeader, APIKeyQuery, HTTPAuthorizationCredentials, HTTPBasic, HTTPBasicCredentials, HTTPBearer, OAuth2PasswordBearer,
                              OAuth2PasswordRequestForm, SecurityScopes)
from fastapi.staticfiles import StaticFiles
from pydantic import BaseModel
from starlette.exceptions import HTTPException as StarletteHTTPException

log = []


@contextlib.asynccontextmanager
async def lifespan(app):
    log.append('startup')
    yield {'db': 'the db'}
    log.append('shutdown')


async def verify(x_key: str | None = None):
    log.append(f'verify {x_key}')
    if x_key == 'bad':
        raise HTTPException(403, detail={'why': 'bad key'}, headers={'X-Why': 'key'})


app = FastAPI(lifespan=lifespan, dependencies=[Depends(verify)], servers=[{'url': 'https://example.com', 'description': 's'}], openapi_tags=[{'name': 'r', 'description': 'router'}])
app.add_middleware(GZipMiddleware, minimum_size=2000)
app.add_middleware(CORSMiddleware, allow_origins=['https://a.example'], allow_credentials=True, allow_methods=['GET', 'POST'], allow_headers=['X-A'], expose_headers=['X-B'])


@app.middleware('http')
async def timing(request: Request, call_next):
    log.append(f'> {request.method} {request.url.path}')
    response = await call_next(request)
    response.headers['X-Seen'] = request.url.path.encode('ascii', 'replace').decode()
    log.append(f'< {response.status_code}')
    return response


class UnicornError(Exception):
    def __init__(self, name):
        self.name = name


@app.exception_handler(UnicornError)
async def on_unicorn(request: Request, exc: UnicornError):
    return JSONResponse(status_code=418, content={'message': f'{exc.name} did something'})


@app.exception_handler(StarletteHTTPException)
async def on_http(request, exc):
    log.append(f'http {exc!r}')
    return await http_exception_handler(request, exc)


@app.exception_handler(RequestValidationError)
async def on_validation(request, exc):
    log.append(f'validation {len(exc.errors())} body={exc.body!r}')
    if request.query_params.get('mine'):
        return JSONResponse(status_code=400, content=jsonable_encoder({'detail': exc.errors(), 'body': exc.body}))
    return await request_validation_exception_handler(request, exc)


# Dependencies with yield, nested and cached.
def gen(name, fail=False):
    async def dep():
        log.append(f'{name} open')
        try:
            yield name
        except Exception as e:
            log.append(f'{name} saw {type(e).__name__}')
            raise
        finally:
            log.append(f'{name} close')
    return dep


def sync_dep(base: Annotated[str, Depends(gen('A'))]):
    log.append('S open')
    try:
        yield base + 'S'
    finally:
        log.append('S close')


class Pager:
    def __init__(self, skip: int = 0, limit: int = 10):
        self.skip, self.limit = skip, limit


class Checker:
    def __init__(self, word):
        self.word = word

    def __call__(self, q: str = ''):
        return self.word in q


calls = []


def counted():
    calls.append(1)
    return len(calls)


@app.get('/deps')
async def deps(s: Annotated[str, Depends(sync_dep)], a: Annotated[str, Depends(gen('B'))], p: Annotated[Pager, Depends()], has: Annotated[bool, Depends(Checker('bar'))],
               n1: Annotated[int, Depends(counted)], n2: Annotated[int, Depends(counted)], n3: Annotated[int, Depends(counted, use_cache=False)], fail: int = 0):
    log.append('endpoint')
    if fail == 1:
        raise HTTPException(404, 'no')
    if fail == 2:
        raise UnicornError('U')
    if fail == 3:
        raise RuntimeError('boom')
    return dict(s=s, a=a, skip=p.skip, limit=p.limit, has=has, n=[n1 == n2, n2 == n3])


r = APIRouter(prefix='/r', tags=['r'], responses={404: {'description': 'Not found'}}, dependencies=[Depends(gen('R'))])


class Message(BaseModel):
    message: str


@r.get('/{name}', responses={200: {'content': {'text/html': {}}}, 409: {'model': Message, 'description': 'Conflict'}}, operation_id='get_r', deprecated=True)
async def in_router(name: str, request: Request):
    return {'name': name, 'url': str(request.url_for('in_router', name='zz')), 'db': request.state.db, 'base': str(request.base_url)}


app.include_router(r)
app.include_router(r, prefix='/v2', include_in_schema=False)

oauth = OAuth2PasswordBearer(tokenUrl='token', scopes={'me': 'Read me', 'items': 'Read items'})


async def current(scopes: SecurityScopes, token: Annotated[str, Depends(oauth)]):
    if token != 'tok':
        raise HTTPException(401, 'Could not validate', headers={'WWW-Authenticate': f'Bearer scope="{scopes.scope_str}"'})
    return {'token': token, 'scopes': scopes.scopes}


@app.post('/token')
async def token(form: Annotated[OAuth2PasswordRequestForm, Depends()]):
    return {'access_token': form.username, 'scopes': form.scopes, 'grant': form.grant_type}


@app.get('/me')
async def me(u: Annotated[dict, Security(current, scopes=['me', 'items'])]):
    return u


@app.get('/basic')
async def basic(c: Annotated[HTTPBasicCredentials, Depends(HTTPBasic(realm='x'))]):
    return c


@app.get('/bearer')
async def bearer(c: Annotated[HTTPAuthorizationCredentials | None, Depends(HTTPBearer(auto_error=False))]):
    return c


@app.get('/keys')
async def keys(q: Annotated[str | None, Depends(APIKeyQuery(name='k', auto_error=False))], h: Annotated[str, Depends(APIKeyHeader(name='X-K'))],
               c: Annotated[str | None, Depends(APIKeyCookie(name='ck', auto_error=False))]):
    return [q, h, c]


@app.post('/bg')
async def bg(tasks: BackgroundTasks, to: str = 'x'):
    def work(n, *, m):
        log.append(f'bg {n} {m}')

    async def awork():
        await asyncio.sleep(0)
        log.append('bg async')
    tasks.add_task(work, to, m=1)
    tasks.add_task(awork)
    log.append('bg endpoint')
    return {'queued': len(tasks.tasks)}


@app.get('/stream')
async def stream(kind: str = 'async', n: int = 3):
    async def agen():
        for i in range(n):
            yield f'line {i}\n'
            await asyncio.sleep(0)
        log.append('stream end')

    def sgen():
        for i in range(n):
            yield b'%d,' % i
    return StreamingResponse(agen() if kind == 'async' else sgen(), media_type='text/plain', headers={'x-kind': kind})


tmp = tempfile.TemporaryDirectory()
with open(tmp.name + '/f.txt', 'w') as f:
    f.write('0123456789' * 30)
os.utime(tmp.name + '/f.txt', (1700000000, 1700000000))
app.mount('/static', StaticFiles(directory=tmp.name), name='static')


@app.get('/file')
async def file():
    return FileResponse(tmp.name + '/f.txt', filename='naïve.txt', headers={'last-modified': 'x', 'etag': 'e'})


@app.get('/html', response_class=HTMLResponse)
def html():
    return '<p>ž</p>'


@app.get('/go')
async def go():
    return RedirectResponse('/html?a=b c', status_code=307)


@app.get('/big')
async def big():
    return {'x': ['a longer text'] * 300}


class FormModel(BaseModel):
    username: str
    n: int = 1
    tags: list[str] = []


@app.post('/form')
async def form(a: Annotated[str, Form()], b: Annotated[int, Form(ge=0)] = 1, many: Annotated[list[str], Form()] = []):
    return dict(a=a, b=b, many=many)


@app.post('/formmodel')
async def formmodel(d: Annotated[FormModel, Form()]):
    return d


@app.post('/upload')
async def upload(f: UploadFile, small: Annotated[bytes, File()], note: Annotated[str, Form()], more: list[UploadFile] = []):
    head = await f.read(4)
    await f.seek(0)
    return dict(name=f.filename, type=f.content_type, size=f.size, head=head.decode('latin-1'), all=len(await f.read()), small=len(small), note=note, more=[(m.filename, m.size) for m in more],
                headers=dict(f.headers))


@app.get('/badresponse', response_model=Message)
async def badresponse():
    return {'message': [1]}


@app.websocket('/ws/{room}')
async def ws(sock: WebSocket, room: int, q: str | None = None, key: Annotated[str, Depends(gen('W'))] = ''):
    if q == 'no':
        raise WebSocketException(1008, 'policy')
    await sock.accept(subprotocol='p')
    try:
        while True:
            m = await sock.receive_json()
            await sock.send_json({'room': room, 'q': q, 'key': key, 'echo': m})
            if m == 'text':
                await sock.send_text(await sock.receive_text())
            if m == 'close':
                await sock.close(4000, 'bye')
                return
    except WebSocketDisconnect as e:
        log.append(f'ws gone {e.code}')


def plain(request):
    return Response('plain', media_type='text/plain')


app.add_route('/plain', plain)


def flush():
    print('    log', log)
    log.clear()


if __name__ == '__main__':  # another server can import the application
    with TestClient(app, raise_server_exceptions=False) as c:
        def do(*a, **kw):
            res = show(c, *a, **kw)
            flush()
            return res
        for q in ('', '?skip=3&limit=x', '?skip=3&q=foobar', '?fail=1', '?fail=2', '?fail=3', '?x_key=bad'):
            do('GET', '/deps' + q)
        do('GET', '/r/abc')
        do('GET', '/v2/r/abc', headers={'host': 'other:81'})
        do('GET', '/me')
        do('GET', '/me', headers={'Authorization': 'Bearer nope'})
        do('GET', '/me', headers={'Authorization': 'Bearer tok'})
        do('GET', '/basic')
        do('GET', '/basic', auth=('u', 'p:q'))
        do('GET', '/basic', headers={'Authorization': 'Basic !!!'})
        do('GET', '/bearer')
        do('GET', '/bearer', headers={'Authorization': 'bearer x y'})
        do('GET', '/keys')
        do('GET', '/keys?k=1', headers={'X-K': '2', 'Cookie': 'ck=3'})
        do('POST', '/token', data={'username': 'bob', 'password': 'pw', 'scope': 'a b:c', 'grant_type': 'password'})
        do('POST', '/token', data={'username': 'bob', 'grant_type': 'other'})
        do('POST', '/bg?to=me')
        do('GET', '/stream')
        do('GET', '/stream?kind=sync&n=4')
        do('GET', '/static/f.txt', headers={'range': 'bytes=5-9'})
        r1 = c.get('/file')
        print(r1.status_code, r1.headers['content-disposition'], r1.headers['content-type'], len(r1.content))
        flush()
        do('GET', '/static/none.txt')
        do('GET', '/html')
        do('GET', '/go', follow_redirects=False)
        do('GET', '/go')
        r2 = c.get('/big')
        print(r2.status_code, r2.headers.get('content-encoding'), r2.headers.get('vary'), len(r2.content))
        flush()
        do('GET', '/plain', headers={'Origin': 'https://a.example'})
        do('OPTIONS', '/deps', headers={'Origin': 'https://a.example', 'Access-Control-Request-Method': 'GET', 'Access-Control-Request-Headers': 'X-A'})
        do('OPTIONS', '/deps', headers={'Origin': 'https://b.example', 'Access-Control-Request-Method': 'PUT'})
        do('POST', '/form', data={'a': 'x y&=ž', 'b': '5', 'many': ['1', '2']})
        do('POST', '/form', data={'b': '-5'})
        do('POST', '/form?mine=1', data={'a': '', 'b': 'q'})
        do('POST', '/form', json={'a': 1})
        do('POST', '/formmodel', data={'username': 'u', 'n': '3', 'tags': ['a', 'b']})
        do('POST', '/formmodel', data={'n': 'x'})
        B = {'content-type': 'multipart/form-data; boundary=bnd'}
        def part(name, data, file=None, ct=None):
            h = f'Content-Disposition: form-data; name="{name}"' + (f'; filename="{file}"' if file is not None else '') + (f'\r\nContent-Type: {ct}' if ct else '')
            return b'--bnd\r\n' + h.encode() + b'\r\n\r\n' + data + b'\r\n'
        end = b'--bnd--\r\n'
        do('POST', '/upload', content=part('f', b'\x00\x01abc' * 10, 'a.bin', 'application/x-a') + part('small', b'123', 's') + part('note', 'ž'.encode()) + part('more', b'1', 'm1') + part('more', b'22', 'm2') + end, headers=B)
        do('POST', '/upload', content=part('f', b'x', '', None) + part('note', b'n') + end, headers=B)
        do('POST', '/upload', content=b'--bnd\r\nbroken', headers=B)
        do('POST', '/upload', content=b'', headers={'content-type': 'multipart/form-data'})
        x = c.post('/upload', files={'f': ('big.txt', io.BytesIO(b'z' * 1200000), 'text/plain'), 'small': b'q'}, data={'note': 'n'})
        print(x.status_code, x.json())
        flush()
        do('GET', '/badresponse')
        do('GET', '/zzz')
        do('DELETE', '/deps')
        with c.websocket_connect('/ws/5?q=a', subprotocols=['p', 'z']) as w:
            print('ws', w.accepted_subprotocol)
            w.send_json([1, None])
            print(w.receive_json())
            w.send_json('text')
            print(w.receive_json())
            w.send_text('ž')
            print(w.receive_text())
        flush()
        with c.websocket_connect('/ws/5') as w:
            w.send_json('close')
            print(w.receive_json(), w.receive())
        flush()
        for url in ('/ws/x', '/ws/5?q=no', '/nows'):
            try:
                with c.websocket_connect(url) as w:
                    print('connected')
            except WebSocketDisconnect as e:
                print(url, 'disconnect', e.code, e.reason)
            flush()
        openapi(c)
        for path in ('/docs', '/redoc', '/docs/oauth2-redirect'):
            do('GET', path)
    flush()
    c = TestClient(app)
    for url in ('/badresponse', '/deps?fail=3'):
        try:
            c.get(url)
        except ResponseValidationError as e:
            print(type(e).__name__, e.errors(), e.body)
        except Exception as e:
            print(type(e).__name__, e)
        flush()
    tmp.cleanup()
