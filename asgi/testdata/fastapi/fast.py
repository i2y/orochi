"""An application of FastAPI, for the comparison with uvicorn."""

import asyncio
import datetime
import decimal
import enum
import os
import uuid
from contextlib import asynccontextmanager
from typing import Annotated

from fastapi import (BackgroundTasks, Body, Cookie, Depends, FastAPI, Header,
                     HTTPException, Path, Query, Request, Response)
from fastapi.middleware.cors import CORSMiddleware
from fastapi.middleware.gzip import GZipMiddleware
from fastapi.responses import FileResponse, JSONResponse, RedirectResponse, StreamingResponse
from fastapi.staticfiles import StaticFiles
from pydantic import BaseModel, Field, field_validator

done = []
files = os.path.join(os.path.dirname(__file__), "files")


@asynccontextmanager
async def lifespan(app):
    app.state.started = "yes"
    yield {"shared": [1, 2]}


app = FastAPI(lifespan=lifespan)
app.add_middleware(GZipMiddleware, minimum_size=2000)
app.add_middleware(CORSMiddleware, allow_origins=["http://a.example"], allow_methods=["GET", "PUT"])
app.mount("/static", StaticFiles(directory=files))


class Color(enum.Enum):
    red = "red"
    blue = "blue"


class Part(BaseModel):
    name: str = Field(min_length=2)
    weight: decimal.Decimal | None = None


class Item(BaseModel):
    id: uuid.UUID
    color: Color
    made: datetime.datetime
    parts: list[Part] = []
    tags: set[str] = set()

    @field_validator("tags")
    @classmethod
    def small(cls, v):
        if len(v) > 2:
            raise ValueError("too many tags")
        return v


class Teapot(Exception):
    pass


@app.exception_handler(Teapot)
async def teapot(request, exc):
    return JSONResponse({"I am": "a teapot"}, status_code=418)


@app.middleware("http")
async def mark(request: Request, call_next):
    response = await call_next(request)
    response.headers["X-Mark"] = request.method
    return response


@app.get("/")
def root():
    return {"Hello": "World"}


@app.get("/async")
async def root_async():
    await asyncio.sleep(0)
    return ["a", 1, None, 1.5, True, "\u3042"]


@app.get("/numbers/{n}")
def numbers(n: Annotated[int, Path(ge=1, le=10)], q: Annotated[list[int], Query()] = [], flag: bool = False):
    return {"n": n, "q": q, "flag": flag}


@app.post("/items", status_code=201)
async def create(item: Item) -> Item:
    return item


@app.put("/many")
def many(items: list[Part], note: Annotated[str, Body()] = "none"):
    return {"count": len(items), "note": note}


@app.get("/headers")
def headers(user_agent: Annotated[str | None, Header()] = None, x_token: Annotated[list[str] | None, Header()] = None,
            session: Annotated[str | None, Cookie()] = None):
    return {"user_agent": user_agent, "x_token": x_token, "session": session}


def resource():
    done.append("open")
    try:
        yield "resource"
    finally:
        done.append("close")


@app.get("/depends")
def depends(r: Annotated[str, Depends(resource)]):
    return r


@app.get("/background")
def background(tasks: BackgroundTasks):
    tasks.add_task(done.append, "task")
    return "soon"


@app.get("/state")
def state(request: Request):
    return [request.app.state.started, request.state.shared, str(request.url), request.scope["type"]]


@app.get("/set")
def set_cookie(response: Response):
    response.set_cookie("a", "b", max_age=5, httponly=True)
    response.set_cookie("c", "d")
    response.status_code = 202
    return None


@app.get("/fails/{how}")
def fails(how: str):
    if how == "http":
        raise HTTPException(404, detail={"no": how}, headers={"X-Why": "gone"})
    if how == "handled":
        raise Teapot
    raise RuntimeError(how)


@app.get("/redirect")
def redirect():
    return RedirectResponse("/async")


@app.get("/stream")
def stream():
    return StreamingResponse((f"line {i}\n" for i in range(5)), media_type="text/plain")


@app.get("/large")
def large():
    return ["0123456789"] * 1000


@app.get("/empty", status_code=204)
def empty():
    pass


@app.get("/file")
def file():
    return FileResponse(os.path.join(files, "a.txt"), filename="b.txt")


@app.post("/raw")
async def raw(request: Request):
    return Response(bytes(reversed(await request.body())), media_type="application/octet-stream")
