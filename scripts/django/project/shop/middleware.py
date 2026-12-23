from django.utils.decorators import sync_and_async_middleware


@sync_and_async_middleware
def Counted(get_response):
    import asyncio
    import inspect

    def mark(request, response):
        response['X-User'] = request.user.get_username() or '-' if hasattr(request, 'user') else '?'
        return response
    if inspect.iscoroutinefunction(get_response) or asyncio.iscoroutinefunction(get_response):
        async def middleware(request):
            from asgiref.sync import sync_to_async
            response = await get_response(request)
            return await sync_to_async(mark, thread_sensitive=True)(request, response)
    else:
        def middleware(request):
            return mark(request, get_response(request))
    return middleware
