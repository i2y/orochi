from decimal import Decimal

from django.db import migrations


def fill(apps, schema_editor):
    Publisher, Book = apps.get_model('shop', 'Publisher'), apps.get_model('shop', 'Book')
    a = Publisher.objects.create(name='Aoki', founded='1999-12-31')
    b = Publisher.objects.create(name='Blåbær & Co')
    for i, (title, publisher, price, stock, facts) in enumerate([('the first book', a, '12.50', 7, {'pages': 120}), ('Second', a, '8.00', 1, {}), ('<Third>', b, '1234.5', 0, {'pages': 90, 'de': 'ß'}),
                                                               ('Ünïcode 本', b, '3.10', 5, {'pages': 400}), ('A last one', b, '8.00', 50, [1, None])]):
        Book.objects.create(title=title, slug=f'book-{i}', kind='pa'[i % 2], price=Decimal(price), stock=stock, publisher=publisher, facts=facts)
    first = Book.objects.get(slug='book-0')
    first.related.add(*Book.objects.exclude(pk=first.pk)[:2])


def clear(apps, schema_editor):
    apps.get_model('shop', 'Book').objects.all().delete()
    apps.get_model('shop', 'Publisher').objects.all().delete()
    # The next books get the same ids again, which the requests of the comparison name.
    schema_editor.execute("DELETE FROM sqlite_sequence WHERE name IN ('shop_book', 'shop_publisher')")


class Migration(migrations.Migration):
    dependencies = [('shop', '0001_initial')]
    operations = [migrations.RunPython(fill, clear, elidable=True)]
