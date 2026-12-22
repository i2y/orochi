"""The WSGI application that webspeed asks: the plain answer of app.py, and a
view of Django that answers with JSON, when there is a Django."""

import importlib.util


def app(environ, start_response):
    if environ["PATH_INFO"] == "/plain":
        start_response("200 OK", [("Content-Type", "text/plain"), ("Content-Length", "13")])
        return [b"Hello, World!"]
    return django_app(environ, start_response)


if importlib.util.find_spec("django"):
    if importlib.util.find_spec("compat"):
        import compat  # what Django 3.2 needs on a Python after 3.11

    from django.conf import settings
    from django.core.wsgi import get_wsgi_application
    from django.http import JsonResponse
    from django.urls import path

    def read_item(request, item_id):
        return JsonResponse({"id": item_id, "name": "pen", "price": 1.5, "tags": ["office"]})

    urlpatterns = [path("items/<int:item_id>", read_item)]
    # CommonMiddleware adds the Content-Length.
    settings.configure(ROOT_URLCONF=__name__, ALLOWED_HOSTS=["*"], SECRET_KEY="webspeed",
                       MIDDLEWARE=["django.middleware.common.CommonMiddleware"])
    django_app = get_wsgi_application()
