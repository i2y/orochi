from django.contrib.admin.views.decorators import staff_member_required
from django.http import HttpResponse
from django.urls import path

urlpatterns = [path('staff/', staff_member_required(lambda request: HttpResponse(f'staff {request.user}')))]
