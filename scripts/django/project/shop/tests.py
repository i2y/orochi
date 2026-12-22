from django.core import mail
from django.db import connection
from django.test import TestCase, TransactionTestCase

from .models import Book, Order, Total


class OrderTest(TestCase):
    @classmethod
    def setUpTestData(cls):
        cls.book = Book.objects.get(slug='book-0')

    def test_order(self):
        with self.assertNumQueries(14):
            r = self.client.post('/book/book-0/', {'count': 2, 'customer': 'a@b.example'}, follow=True)
        self.assertRedirects(r, f'/order/{Order.objects.get().pk}/')
        self.assertContains(r, '2 × <b>the first book</b>')
        self.assertEqual(Total.objects.get().sold, 2)
        self.book.refresh_from_db()
        self.assertEqual(self.book.stock, 5)

    def test_too_many(self):
        r = self.client.post('/book/book-0/', {'count': 8, 'customer': 'a@b.example'})
        self.assertFormError(r, 'form', 'count', 'Only 7 left.')
        self.assertTemplateUsed(r, 'shop/book.html')

    async def test_async(self):
        self.assertEqual((await self.async_client.get('/later/')).content, b'ab')

    def test_mail(self):
        mail.send_mail('Hé', 'text', 'a@b.example', ['c@b.example'])
        self.assertIn('=?utf-8?', mail.outbox[0].message().as_string())


class CommitTest(TransactionTestCase):
    def test_tables(self):
        self.assertIn('shop_total', connection.introspection.table_names())
