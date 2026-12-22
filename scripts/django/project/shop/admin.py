from django.contrib import admin

from .models import Book, Order, Publisher


class BookInline(admin.TabularInline):
    model = Book
    extra = 1
    fields = ['title', 'slug', 'price']


@admin.register(Publisher)
class PublisherAdmin(admin.ModelAdmin):
    inlines = [BookInline]
    date_hierarchy = 'founded'


@admin.register(Book)
class BookAdmin(admin.ModelAdmin):
    list_display = ['title', 'kind', 'price', 'stock', 'publisher', 'cheap']
    list_filter = ['kind', 'publisher']
    list_editable = ['stock']
    search_fields = ['title', 'publisher__name']
    prepopulated_fields = {'slug': ['title']}
    filter_horizontal = ['related']
    fieldsets = [(None, {'fields': ['title', 'slug', 'kind', 'publisher']}), ('More', {'classes': ['collapse'], 'fields': [('price', 'stock'), 'related', 'facts', 'updated']})]
    actions = ['empty']

    @admin.display(boolean=True, ordering='price')
    def cheap(self, book):
        return book.price < 10

    @admin.action(description='Sell out')
    def empty(self, request, queryset):
        self.message_user(request, f'{queryset.update(stock=0)} books')

admin.site.register(Order)
