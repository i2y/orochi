from django import forms
from django.utils.translation import gettext_lazy as _

from .models import Book, Order


class OrderForm(forms.ModelForm):
    class Meta:
        model = Order
        fields = ['count', 'customer', 'slip']

    def __init__(self, *args, book, **kw):
        super().__init__(*args, **kw)
        self.instance.book = book

    def clean_count(self):
        n = self.cleaned_data['count']
        if n > self.instance.book.stock:
            raise forms.ValidationError(_('Only %(n)d left.'), params={'n': self.instance.book.stock}, code='few')
        return n


class SearchForm(forms.Form):
    q = forms.CharField(required=False, max_length=10, label=_('Search'))
    kind = forms.MultipleChoiceField(required=False, choices=Book.Kind.choices, widget=forms.CheckboxSelectMultiple)
    since = forms.DateField(required=False, widget=forms.SelectDateWidget(years=[2025, 2026]))
    most = forms.DecimalField(required=False, localize=True)
