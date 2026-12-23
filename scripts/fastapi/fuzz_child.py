"""Runs the applications of fuzz.py inside the Python under test: one line of JSON for each case, before and after it.

A case is the source of an application and requests. The source is executed statement by statement, so that one wrong statement does not end
the whole application, and the requests go straight to the ASGI callable: any bytes can be sent. The result is a list of texts: what loading
printed, the OpenAPI document, the routes, one for each request, and whether the answers are the same when all requests run at the same time.

    fuzz_child.py PATHS         the cases are lines of stdin (fuzz.py starts it so); PATHS is a list for sys.path as JSON
    fuzz_child.py PATHS FILE    runs the cases of FILE, which fuzz.py --record wrote, and compares the results with those in it"""

import __future__
import ast
import asyncio
import json
import logging
import re
import sys
import types
import urllib.parse
import warnings

PRELUDE = '''
import asyncio, base64, collections, contextvars, dataclasses, datetime as dt, decimal, enum, ipaddress, json, pathlib, re, typing, uuid
from collections import deque, namedtuple
from collections.abc import AsyncIterator, Iterator, Mapping, Sequence
from dataclasses import dataclass
from datetime import date, datetime, time, timedelta, timezone
from decimal import Decimal
from fractions import Fraction
from ipaddress import IPv4Address, IPv4Network, IPv6Address
from typing import Annotated, Any, ClassVar, Generic, Literal, NamedTuple, NotRequired, Optional, Required, TypedDict, TypeVar, Union
from uuid import UUID

import pydantic
from annotated_types import Ge, Gt, Le, Len, Lt, MultipleOf
from fastapi import (APIRouter, BackgroundTasks, Body, Cookie, Depends, FastAPI, File, Form, Header, HTTPException, Path, Query, Request,
                     Response, Security, UploadFile, status)
from fastapi.encoders import jsonable_encoder
from fastapi.exception_handlers import http_exception_handler, request_validation_exception_handler
from fastapi.exceptions import RequestValidationError, ResponseValidationError
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import HTMLResponse, JSONResponse, PlainTextResponse, RedirectResponse, StreamingResponse
from fastapi.security import (APIKeyCookie, APIKeyHeader, APIKeyQuery, HTTPAuthorizationCredentials, HTTPBasic, HTTPBasicCredentials, HTTPBearer, HTTPDigest,
                              OAuth2AuthorizationCodeBearer, OAuth2PasswordBearer, OpenIdConnect, OAuth2PasswordRequestForm, SecurityScopes)
from pydantic import (AfterValidator, AliasChoices, AliasGenerator, AliasPath, AnyUrl, AwareDatetime, Base64Bytes, Base64Str, BaseModel, BeforeValidator,
                      ByteSize, ConfigDict, Discriminator, Field, FiniteFloat, HttpUrl, Json, NaiveDatetime, NonNegativeInt, PlainSerializer,
                      PlainValidator, PositiveFloat, PositiveInt, PrivateAttr, RootModel, SecretBytes, SecretStr, SerializeAsAny, StrictBool, StrictFloat,
                      StrictInt, StrictStr, StringConstraints, Tag, TypeAdapter, ValidationError, WithJsonSchema, WrapSerializer, WrapValidator,
                      computed_field, field_serializer, field_validator, model_serializer, model_validator)
from pydantic_core import PydanticCustomError
from pydantic.alias_generators import to_camel, to_pascal, to_snake
from starlette.exceptions import HTTPException as StarletteHTTPException

T, K = TypeVar('T'), TypeVar('K')
LOG = []
callbacks = None

TURN = contextvars.ContextVar('TURN')


def turn(*values):
    """The value that the request asks for."""
    return values[TURN.get() % len(values)]()


class Oops(Exception):
    def __init__(self, what=None):
        self.what = what
        super().__init__(what)


def same(v):
    return v


def to_text(v):
    return f'<{v}>'


def twice(v):
    return [v, v]


def as_repr(v):
    return repr(v)


def wrong(v):
    raise ValueError('wrong value')


def asserts(v):
    assert v, 'must be true'
    return v


def not_odd(v):
    if isinstance(v, int) and v % 2:
        raise ValueError(f'{v} is odd')
    return v


def split(v):
    return v.split(',') if isinstance(v, str) else v


def strip(v):
    return v.strip() if isinstance(v, str) else v


def custom(v):
    if v in (1, 'a', None, ''):
        raise PydanticCustomError('own_error', 'own {word} error', {'word': 'very', 'v': v})
    return v


def w_same(v, handler):
    return handler(v)


def w_text(v, handler):
    return f'{handler(v)}!'


def w_catch(v, handler):
    try:
        return handler(v)
    except ValidationError as e:
        raise ValueError(f'{e.error_count()} caught')


def w_info(v, handler, info):
    LOG.append(f'{info.field_name if hasattr(info, "field_name") else None} {info.mode}')
    return handler(v)


def kind_of(v):
    return v.get('kind') if isinstance(v, dict) else getattr(v, 'kind', None)


def type_of(v):
    return 'int' if isinstance(v, int) else 'str' if isinstance(v, str) else None


async def told(f):
    """What an uploaded file is."""
    if isinstance(f, list):
        return [await told(x) for x in f]
    if isinstance(f, UploadFile):
        return [f.filename, f.size, f.content_type, sorted(f.headers.items()), (await f.read()).decode('latin-1')]
    return f if f is None else repr(f)


def told_now(f):
    if isinstance(f, list):
        return [told_now(x) for x in f]
    if isinstance(f, UploadFile):
        return [f.filename, f.size, f.content_type, sorted(f.headers.items()), f.file.read().decode('latin-1')]
    return f if f is None else repr(f)
'''


def normal(text):
    """A result without what may differ: addresses, id()s and the time of a cookie's end."""
    return re.sub(r'0x[0-9a-f]{6,}', '0x_', re.sub(r'expires=\w+, [\w :]+ GMT', 'expires=_', re.sub(r'\b(app\.\w+):\d{8,}', r'\1:_', text)))


def text_of(e):
    more = f' from {type(e.__cause__).__name__}' if e.__cause__ is not None else ''
    if isinstance(e, BaseExceptionGroup):
        return f'{type(e).__name__}[{", ".join(map(text_of, e.exceptions))}]{more}'
    try:
        return f'{type(e).__module__}.{type(e).__name__}: {e}{more}'
    except Exception as x:
        return f'{type(e).__name__}: str() raises {type(x).__name__}: {x}{more}'


class Lines(logging.Handler):
    """Puts what is logged into a list."""

    def __init__(self, lines):
        super().__init__(logging.WARNING)
        self.lines = lines

    def emit(self, record):
        self.lines.append(f'{record.name} {record.levelname}: {record.getMessage()}')


class App:
    """A loaded application."""

    def __init__(self, source):
        self.source = source
        # Other addresses for another length of the source: FastAPI and Pydantic order some names by id().
        self.ballast = [type('Ballast', (), {}) for _ in range(len(source) % 7)]
        module = sys.modules['app'] = types.ModuleType('app')
        exec(compiled, module.__dict__)
        self.names = module.__dict__
        self.log = self.names['LOG']
        # A ResourceWarning comes when the collector finds the file, which is at another time in each Python.
        warnings.showwarning = lambda message, category, *rest: category is ResourceWarning or self.log.append(f'{category.__name__}: {message}')
        logging.getLogger().handlers = [Lines(self.log)]
        tree = ast.parse(source)
        flags = __future__.annotations.compiler_flag if source.startswith('from __future__ import annotations') else 0
        for n, statement in enumerate(tree.body):
            try:
                exec(compile(ast.Module([statement], []), 'app.py', 'exec', flags, True), module.__dict__)
            except Exception as e:
                name = getattr(statement, 'name', None) or type(statement).__name__
                self.log.append(f'{name} raises {text_of(e)}')
        self.loaded = '\n'.join(self.log)
        self.log.clear()

    def documents(self):
        """The OpenAPI document and the routes."""
        app = self.names.get('app')
        try:
            doc = json.dumps(app.openapi(), ensure_ascii=False, default=lambda v: f'not JSON: {v!r}')
        except Exception as e:
            doc = 'raises ' + text_of(e)
        self.log.clear()
        return [doc, json.dumps([[r.path, sorted(getattr(r, 'methods', None) or [])] for r in getattr(app, 'routes', [])])]

    async def ask(self, q):
        path, _, query = q['target'].partition('?')
        scope = {
            'type': 'http', 'asgi': {'version': '3.0', 'spec_version': '2.3'}, 'http_version': '1.1', 'method': q['method'], 'scheme': 'http', 'root_path': '',
            'path': urllib.parse.unquote(path), 'raw_path': path.encode('latin-1'), 'query_string': query.encode('latin-1'), 'state': {},
            'headers': [(k.lower().encode('latin-1'), v.encode('latin-1')) for k, v in q['headers']], 'client': ('127.0.0.1', 1234), 'server': ('127.0.0.1', 80),
        }  # fmt: skip
        body = q['body'].encode('latin-1')
        size = q.get('chunk') or len(body) or 1
        parts = [body[i : i + size] for i in range(0, len(body), size)] or [b'']
        sent = [{'type': 'http.request', 'body': p, 'more_body': i < len(parts) - 1} for i, p in enumerate(parts)]
        self.names['TURN'].set(q.get('turn', 0))
        got = []
        done = asyncio.Event()

        async def receive():
            if sent:
                return sent.pop(0)
            await done.wait()
            return {'type': 'http.disconnect'}

        async def send(message):
            got.append(message)
            if message['type'] == 'http.response.body' and not message.get('more_body'):
                done.set()

        try:
            await self.names['app'](scope, receive, send)
            raised = ''
        except Exception as e:
            raised = text_of(e)
        starts = [m for m in got if m['type'] == 'http.response.start']
        text = b''.join(m.get('body', b'') for m in got if m['type'] == 'http.response.body')
        lines = [f'status {[m["status"] for m in starts]}']
        lines += [f'header {k.decode("latin-1")}: {v.decode("latin-1")}' for m in starts for k, v in m['headers']]
        lines.append('body ' + text.decode('utf-8', 'backslashreplace'))
        if raised:
            lines.append('raises ' + raised)
        lines += [f'log {x}' for x in self.log]
        self.log.clear()
        return '\n'.join(lines)

    async def together(self, requests, alone):
        """Sends all requests at the same time. The answers must be those of the requests that were sent one after the other; the log is mixed."""
        answers = await asyncio.gather(*(asyncio.create_task(self.ask(q)) for q in requests))
        self.log.clear()
        out = []
        for q, p, r in zip(requests, alone, answers):
            p, r = (re.sub(r'(?m)^log (.|\n)*', '', normal(t)).rstrip() for t in (p, r))
            if p != r:
                out.append(f'{json.dumps(q)}\nalone: {p}\ntogether: {r}')
        return '\n'.join(out) or 'the same'


compiled = None


def results(cases):
    """The results of each case. An application stays loaded while the next case has the same source."""
    app = None
    loop = asyncio.new_event_loop()
    try:
        for case in cases:
            if app is None or app.source != case['source']:
                app = App(case['source'])
            # A request for /openapi.json may change the document, so that comes first.
            before = [app.loaded, *app.documents()]
            answers = [loop.run_until_complete(app.ask(q)) for q in case['requests']]
            if len(answers) > 1:
                answers.append(loop.run_until_complete(app.together(case['requests'], answers)))
            yield case, [*before, *answers]
    finally:
        loop.run_until_complete(loop.shutdown_default_executor())
        loop.close()


def replay(name):
    """Runs the cases of a file and prints what is not as it was."""
    with open(name, encoding='utf-8') as f:
        cases = json.load(f)
    same = 0
    for case, got in results(cases):
        different = [(i, p, q) for i, (p, q) in enumerate(zip(case['out'], got)) if normal(p) != normal(q)]
        for i, p, q in different[:3]:
            print(f'seed {case["id"]}, ' + (f'request {json.dumps(case["requests"][i - 3])}' if 2 < i < len(case["requests"]) + 3 else f'result {i}'), f'original: {p}', f'here: {q}', sep='\n')
        same += not different
    print(f'{same} of {len(cases)} applications are the same')


def main():
    global compiled
    sys.path[:0] = json.loads(sys.argv[1])
    warnings.simplefilter('always')
    compiled = compile(PRELUDE, 'prelude', 'exec', dont_inherit=True)
    exec(compiled, {'__name__': 'prelude'})
    if len(sys.argv) > 2:
        return replay(sys.argv[2])
    out = sys.stdout
    sys.stdout = sys.stderr

    def lines():
        for line in sys.stdin:
            case = json.loads(line)
            print(json.dumps({'start': case['id']}), file=out, flush=True)
            yield case

    for case, result in results(lines()):
        print(json.dumps({'id': case['id'], 'out': result}), file=out, flush=True)


if __name__ == '__main__':
    main()
