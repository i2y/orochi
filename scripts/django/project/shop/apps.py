from django.apps import AppConfig


class ShopConfig(AppConfig):
    name = 'shop'
    verbose_name = 'The shop'

    def ready(self):
        from mysite.compat import patch_context
        patch_context()
        from django.db.backends.signals import connection_created

        def wal(connection, **kw):
            with connection.cursor() as c:
                c.execute('PRAGMA journal_mode=wal')
        connection_created.connect(wal, weak=False)
