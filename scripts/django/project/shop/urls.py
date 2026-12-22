from django.urls import path, re_path

from . import views

urlpatterns = [
    path('', views.Books.as_view(), name='books'),
    path('book/<slug:slug>/', views.book, name='book'),
    path('order/<int:pk>/', views.OrderDetail.as_view(), name='order'),
    path('totals.json', views.totals),
    path('export.csv', views.export),
    path('visits/', views.visits),
    path('upload/', views.upload),
    path('echo/', views.echo),
    path('file/', views.file),
    path('fail/<str:kind>/', views.fail),
    path('later/', views.later),
    path('text/', views.text),
    re_path(r'^year/(?P<year>[0-9]{4})/(?:page-(?P<page>\d+)/)?$', views.year, name='year'),
]
