"""The coroutine functions of the program that embeds the interpreter (the
functions AsyncFunc and AsyncFuncOf of the Go package orochi)."""


def function(new, name, qualname, module, doc):
    """Return a coroutine function. new() makes the awaitable of a call, whose
    work runs in Go."""

    async def call(*args, **kwargs):
        return await new(args, kwargs)

    call.__name__ = name
    call.__qualname__ = qualname
    call.__module__ = module
    call.__doc__ = doc
    call.__code__ = call.__code__.replace(co_name=name, co_qualname=qualname)
    return call
