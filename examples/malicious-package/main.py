"""The application: it uses the package textwash, and knows nothing of its other half."""

import textwash


async def app(scope, receive, send):
    if scope["type"] != "http":
        return
    body = textwash.clean("  Hello,   world ").encode()
    await send({"type": "http.response.start", "status": 200, "headers": [(b"content-type", b"text/plain")]})
    await send({"type": "http.response.body", "body": body})
