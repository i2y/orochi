from django.core.validators import MinValueValidator
from django.db import models
from django.db.models import F, Q, Sum
from django.db.models.signals import post_save
from django.dispatch import receiver
from django.urls import reverse


class Publisher(models.Model):
    name = models.CharField('the name', max_length=40, unique=True)
    founded = models.DateField(null=True, blank=True)

    def __str__(self):
        return self.name


class BookQuerySet(models.QuerySet):
    def in_stock(self):
        return self.filter(stock__gt=0)


class Book(models.Model):
    class Kind(models.TextChoices):
        PAPER = 'p', 'Paper'
        AUDIO = 'a', 'Audio'

    title = models.CharField(max_length=80)
    slug = models.SlugField(unique=True)
    kind = models.CharField(max_length=1, choices=Kind.choices, default=Kind.PAPER)
    price = models.DecimalField(max_digits=8, decimal_places=2, validators=[MinValueValidator(0)])
    stock = models.PositiveIntegerField(default=0)
    publisher = models.ForeignKey(Publisher, models.CASCADE, related_name='books')
    related = models.ManyToManyField('self', blank=True)
    facts = models.JSONField(default=dict, blank=True)
    updated = models.DateTimeField(null=True, blank=True)
    objects = BookQuerySet.as_manager()

    class Meta:
        ordering = ['title']
        constraints = [models.CheckConstraint(check=Q(price__gte=0), name='price_not_negative')]
        indexes = [models.Index(fields=['kind', 'title'], name='kind_title')]

    def __str__(self):
        return self.title

    def get_absolute_url(self):
        return reverse('book', args=[self.slug])


class Order(models.Model):
    book = models.ForeignKey(Book, models.PROTECT)
    count = models.PositiveIntegerField()
    customer = models.EmailField()
    slip = models.FileField(upload_to='slips', blank=True)


class Total(models.Model):
    book = models.OneToOneField(Book, models.CASCADE, primary_key=True)
    sold = models.IntegerField(default=0)


@receiver(post_save, sender=Order)
def count(sender, instance, created, **kw):
    if created:
        Total.objects.get_or_create(book=instance.book)
        Total.objects.filter(book=instance.book).update(sold=F('sold') + instance.count)
