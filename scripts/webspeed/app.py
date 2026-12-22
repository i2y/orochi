"""The application that webspeed asks: a plain ASGI application, and routes of
FastAPI that are a coroutine, a function (which runs in a thread), and one
that validates a body."""

from fastapi import FastAPI
from pydantic import BaseModel


class Item(BaseModel):
    id: int
    name: str
    price: float
    tags: list[str] = []


api = FastAPI()
items = {1: Item(id=1, name="pen", price=1.5, tags=["office"])}


@api.get("/async/{item_id}")
async def read_async(item_id: int) -> Item:
    return items[item_id]


@api.get("/sync/{item_id}")
def read_sync(item_id: int) -> Item:
    return items[item_id]


@api.post("/items")
async def create(item: Item) -> Item:
    return item


async def app(scope, receive, send):
    if scope["type"] == "http" and scope["path"] == "/plain":
        await send({"type": "http.response.start", "status": 200,
                    "headers": [(b"content-type", b"text/plain"), (b"content-length", b"13")]})
        await send({"type": "http.response.body", "body": b"Hello, World!"})
        return
    await api(scope, receive, send)
