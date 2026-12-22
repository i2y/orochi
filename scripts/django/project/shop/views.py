import asyncio
import csv
import hashlib
import io
from datetime import datetime, timezone

from django.contrib import messages
from django.core.exceptions import PermissionDenied, SuspiciousOperation
from django.core.signing import TimestampSigner, dumps, loads
from django.db import IntegrityError, transaction
from django.db.models import Avg, Case, Count, Exists, F, OuterRef, Q, Subquery, Sum, Value, When, Window
from django.db.models.functions import Concat, Lower, Rank, TruncYear
from django.http import FileResponse, Http404, HttpResponse, JsonResponse, StreamingHttpResponse
from django.shortcuts import get_object_or_404, redirect, render
from django.utils import timezone as djtz, translation
from django.utils.html import format_html
from django.utils.translation import gettext, ngettext
from django.views.decorators.csrf import csrf_exempt
from django.views.decorators.http import require_POST
from django.views.generic import DetailView, ListView

from .forms import OrderForm, SearchForm
from .models import Book, Order, Publisher


def missing(request, exception):
    return render(request, 'shop/missing.html', {'path': request.path, 'why': type(exception).__name__}, status=404)


class Books(ListView):
    model = Book
    paginate_by = 3
    context_object_name = 'books'

    def get_queryset(self):
        self.form = SearchForm(self.request.GET or None)
        books = Book.objects.select_related('publisher').annotate(orders=Count('order'))
        if self.form.is_valid():
            f = self.form.cleaned_data
            if f['q']:
                books = books.filter(Q(title__icontains=f['q']) | Q(publisher__name__istartswith=f['q']))
            if f['kind']:
                books = books.filter(kind__in=f['kind'])
            if f['most'] is not None:
                books = books.filter(price__lte=f['most'])
        return books

    def get_context_data(self, **kw):
        return super().get_context_data(form=self.form, when=datetime(2026, 12, 23, 1, 2, 3, tzinfo=timezone.utc), n=1234567.891, **kw)


def book(request, slug):
    book = get_object_or_404(Book.objects.prefetch_related('related'), slug=slug)
    form = OrderForm(request.POST or None, request.FILES or None, book=book)
    if request.method == 'POST' and form.is_valid():
        with transaction.atomic():
            order = form.save()
            Book.objects.filter(pk=book.pk).update(stock=F('stock') - order.count)
        messages.success(request, format_html('{} × <b>{}</b>', order.count, book))
        return redirect('order', order.pk)
    return render(request, 'shop/book.html', {'book': book, 'form': form})


class OrderDetail(DetailView):
    model = Order
    template_name = 'shop/order.html'


def totals(request):
    newest = Order.objects.filter(book=OuterRef('pk')).order_by('-pk')
    q = Book.objects.annotate(sold=Sum('order__count'), has=Exists(newest), last=Subquery(newest.values('customer')[:1]), full=Concat(Lower('title'), Value('/'), 'publisher__name'),
                              size=Case(When(stock__gte=5, then=Value('many')), default=Value('few')), place=Window(Rank(), partition_by=[F('publisher')], order_by=F('price').desc()))
    rows = list(q.order_by('pk').values('title', 'sold', 'has', 'last', 'full', 'size', 'place', 'facts', 'updated'))
    with_facts = [b.title for b in Book.objects.filter(facts__pages__gt=100)]
    years = list(Publisher.objects.annotate(y=TruncYear('founded')).values_list('y', 'name').order_by('name'))
    return JsonResponse({'books': rows, 'facts': with_facts, 'years': years, 'price': Book.objects.aggregate(Avg('price'), Sum('stock')), 'sql': str(Book.objects.in_stock().query)})


def export(request):
    # Not in the generator: over ASGI Django runs it in the event loop, where the database is not allowed.
    books = list(Book.objects.values_list('title', 'price').iterator())

    def rows():
        out = io.StringIO()
        w = csv.writer(out)
        for row in [('title', 'price'), *books]:
            w.writerow(row)
            yield out.getvalue()
            out.seek(0)
            out.truncate()
    return StreamingHttpResponse(rows(), content_type='text/csv', headers={'Content-Disposition': 'attachment; filename="books.csv"'})


def visits(request):
    request.session['n'] = n = request.session.get('n', 0) + 1
    request.session.setdefault('seen', []).append(request.GET.get('p', ''))
    request.session.modified = True
    r = HttpResponse(f"{n} {request.session['seen']}")
    r.set_cookie('plain', 'a b;"ü', max_age=60, samesite='Lax')
    r.set_signed_cookie('signed', 'v', salt='s', httponly=True)
    if request.GET.get('p') == 'end':
        request.session.flush()
    return r


@csrf_exempt
def upload(request):
    if request.method == 'PUT':
        return JsonResponse({'size': len(request.body), 'type': request.content_type, 'params': request.content_params})
    files = [{'field': k, 'name': f.name, 'size': f.size, 'type': f.content_type, 'class': type(f).__name__, 'chunks': f.multiple_chunks(),
              'sha': hashlib.sha256(b''.join(f.chunks())).hexdigest()} for k, fs in request.FILES.lists() for f in fs]
    return JsonResponse({'post': dict(request.POST.lists()), 'files': files})


@csrf_exempt
def echo(request):
    names = ['REQUEST_METHOD', 'PATH_INFO', 'SCRIPT_NAME', 'QUERY_STRING', 'CONTENT_TYPE', 'CONTENT_LENGTH', 'HTTP_X_ONE', 'REMOTE_ADDR']
    return JsonResponse({'meta': {n: request.META.get(n) for n in names}, 'get': dict(request.GET.lists()), 'post': dict(request.POST.lists()), 'path': request.path,
                         'full': request.get_full_path(), 'secure': request.is_secure(), 'accepts': request.accepts('text/html'), 'body': request.method == 'PATCH' and len(request.body)})


def file(request):
    return FileResponse(io.BytesIO(b'0123456789' * 5000), as_attachment=True, filename='naïve €.bin')


def fail(request, kind):
    if kind == 'denied':
        raise PermissionDenied('no')
    if kind == 'suspicious':
        raise SuspiciousOperation('odd')
    if kind == 'integrity':
        try:
            with transaction.atomic():
                Publisher.objects.create(name='Kept?')
                Publisher.objects.create(name='Kept?')
        except IntegrityError as e:
            return HttpResponse(f'{e} {Publisher.objects.filter(name="Kept?").exists()}')
    if kind == '404':
        raise Http404('nothing here')
    raise ZeroDivisionError('the view fails')


async def later(request):
    a, b = await asyncio.gather(asyncio.sleep(0.01, 'a'), asyncio.sleep(0, 'b'))
    return HttpResponse(a + b)


def text(request):
    signed = dumps({'a': [1, 'é']}, compress=True)
    with translation.override('de'):
        de = [gettext('Monday'), ngettext('%d hour', '%d hours', 2) % 2]
    return HttpResponse('\n'.join([gettext('This field is required.'), *de, str(loads(signed)), TimestampSigner().unsign(TimestampSigner().sign('x')),
                                   str(djtz.localtime(datetime(2026, 7, 1, tzinfo=timezone.utc))), translation.get_language()]), content_type='text/plain; charset=utf-8')


def year(request, year, page=None):
    return HttpResponse(f'{year!r} {page!r}')
