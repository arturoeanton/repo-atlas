from django.db import models


class Author(models.Model):
    name = models.CharField(max_length=100)


class Book(models.Model):
    title = models.CharField(max_length=200)
    published = models.BooleanField(default=False)


class Article(models.Model):
    title = models.CharField(max_length=200)
