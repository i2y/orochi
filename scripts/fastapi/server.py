"""A FastAPI application under uvicorn (h11, asyncio) in this process, asked over sockets: keep-alive, pipelining, chunks, many requests at once, threads, sub-applications, dependency overrides."""
import asyncio
import contextvars
import json
import logging
import sys
import threading
import time
from typing import Annotated

import httpx
import uvicorn
from fastapi import BackgroundTasks, Depends, FastAPI, Request
from fastapi.responses import StreamingResponse
from fastapi.testclient import TestClient
from pydantic import BaseModel, Field
from starlette.middleware.base import BaseHTTPMiddleware

logging.basicConfig(stream=sys.stdout, level=logging.INFO, format='LOG %(name)s %(levelname)s %(message)s')
logging.getLogger('httpx').setLevel(logging.WARNING)
var = contextvars.ContextVar('var', default='unset')
done = []


class Item(BaseModel):
    id: int = Field(gt=0)
    name: str
    tags: list[str] = []


async def ctx(request: Request):
    var.set(request.headers.get('x-id', 'none'))
    return var.get()


app = FastAPI(root_path_in_servers=False)
sub = FastAPI(title='sub')
app.mount('/sub', sub)


@sub.get('/where')
async def where(request: Request):
    return {'root': request.scope['root_path'], 'path': request.scope['path'], 'url': str(request.url_for('where')).split(':', 2)[-1].partition('/')[2]}


@app.get('/async/{n}')
async def a(n: int, c: Annotated[str, Depends(ctx)]):
    await asyncio.sleep(0.001 * (n % 3))
    return {'n': n, 'same': var.get() == c == str(n)}


@app.get('/sync/{n}')
def s(n: int, c: Annotated[str, Depends(ctx)]):
    time.sleep(0.001 * (n % 3))
    return {'n': n, 'same': var.get() == c == str(n), 'main': threading.current_thread() is threading.main_thread()}


@app.post('/items')
async def items(item: Item, tasks: BackgroundTasks) -> Item:
    tasks.add_task(done.append, item.id)
    return item


async def echo(request: Request):
    # Read here: a StreamingResponse takes what still arrives for a disconnect.
    parts = [part async for part in request.stream() if part]

    async def body():
        for part in parts:
            yield part.upper()
    return StreamingResponse(body(), media_type='text/plain')


@app.get('/boom')
async def boom():
    raise ValueError('boom')


class Late(BaseHTTPMiddleware):
    async def dispatch(self, request, call_next):
        r = await call_next(request)
        r.headers['x-late'] = '1'
        return r


outer = FastAPI()
outer.add_api_route('/echo', echo, methods=['POST'])
outer.mount('/', app)
app.add_middleware(Late)


def lines(raw):
    return [x for x in raw.split(b'\r\n') if not x.lower().startswith(b'date:')]


async def raw(port, *parts, pause=0.02):
    r, w = await asyncio.open_connection('127.0.0.1', port)
    for p in parts:
        w.write(p)
        await w.drain()
        await asyncio.sleep(pause)
    data = await asyncio.wait_for(r.read(), 20)
    w.close()
    print(lines(data))


async def main():
    server = uvicorn.Server(uvicorn.Config(outer, host='127.0.0.1', port=0, loop='asyncio', http='h11', log_config=None, access_log=False))
    task = asyncio.create_task(server.serve())
    while not server.started:
        await asyncio.sleep(0.01)
    port = server.servers[0].sockets[0].getsockname()[1]
    async with httpx.AsyncClient(base_url=f'http://127.0.0.1:{port}', limits=httpx.Limits(max_connections=20), timeout=60) as c:
        for kind in ('async', 'sync'):
            rs = await asyncio.gather(*(c.get(f'/{kind}/{i}', headers={'x-id': str(i)}) for i in range(200)))
            print(kind, {r.status_code for r in rs}, [r.json()['n'] for r in rs] == list(range(200)), {tuple(r.json().items())[1:] for r in rs}, {r.headers['x-late'] for r in rs})
        rs = await asyncio.gather(*(c.post('/items', json={'id': i, 'name': 'n' * i, 'tags': ['t'] * (i % 4)}) for i in range(100)))
        # A background task runs after the client has its response.
        for _ in range(1000):
            if len(done) >= 99:
                break
            await asyncio.sleep(0.01)
        print([r.status_code for r in rs].count(200), rs[0].text, rs[7].text, len(done), sorted(done) == list(range(1, 100)))

        async def gen():
            for i in range(5):
                yield b'chunk%d ' % i
        r = await c.post('/echo', content=gen())
        print(r.status_code, r.headers.get('transfer-encoding'), r.text)
        r = await c.post('/echo', content=b'x' * 300000)
        print(r.status_code, len(r.content), set(r.content))
        for u in ('/sub/where', '/sub/openapi.json', '/sub/docs', '/sub/none', '/boom', '/async/x'):
            r = await c.get(u)
            print(u, r.status_code, r.text[:1500].replace(str(port), 'PORT'))
    H = b'Host: h\r\n'
    await raw(port, b'GET /async/3 HTTP/1.1\r\n' + H + b'X-Id: 3\r\n\r\nGET /sync/4 HTTP/1.1\r\n' + H + b'x-id: 4\r\nConnection: close\r\n\r\n')
    await raw(port, b'POST /items HTTP/1.1\r\n' + H + b'Content-Type: application/json\r\nContent-Length: 22\r\nConnection: close\r\n\r\n', b'{"id": 5, ', b'"name": "z"}')
    await raw(port, b'POST /items HTTP/1.1\r\n' + H + b'Content-Type: application/json\r\nExpect: 100-continue\r\nContent-Length: 2\r\nConnection: close\r\n\r\n', b'{}')
    await raw(port, b'GET /async/1 HTTP/1.0\r\n\r\n')
    await raw(port, b'NONSENSE\r\n\r\n')
    await raw(port, b'POST /echo HTTP/1.1\r\n' + H + b'Transfer-Encoding: chunked\r\nConnection: close\r\n\r\n3\r\nabc\r\n', b'2;x=y\r\nde\r\n0\r\n\r\n')
    server.should_exit = True
    await task

asyncio.run(main(), debug=False)

app.dependency_overrides[ctx] = lambda: 'fake'
with TestClient(app) as c:
    print(c.get('/async/1').json())
app.dependency_overrides.clear()
print(json.dumps(sub.openapi())[:300])
