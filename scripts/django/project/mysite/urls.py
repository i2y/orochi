from django.contrib import admin
from django.urls import include, path, re_path
from django.views.i18n import JavaScriptCatalog
from django.views.static import serve

from . import settings

urlpatterns = [
    path('admin/doc/', include('shop.urls_extra')),
    path('admin/', admin.site.urls),
    path('i18n/', include('django.conf.urls.i18n')),
    path('jsi18n/', JavaScriptCatalog.as_view(packages=['django.contrib.admin']), name='javascript-catalog'),
    re_path(r'^media/(?P<path>.*)$', serve, {'document_root': settings.MEDIA_ROOT}),
    path('', include('shop.urls')),
]
handler404 = 'shop.views.missing'
