from django.http import JsonResponse
from django.views.decorators.http import require_http_methods
from rest_framework import generics, viewsets
from rest_framework.decorators import action, api_view
from rest_framework.response import Response

from api.models import Author, Book
from api.serializers import AuthorSerializer, BookSerializer
from api.services import articles


def article_detail(request, pk):
    return JsonResponse(articles.get_article(pk))


@require_http_methods(["GET"])
def tag_detail(request, slug):
    return JsonResponse({"slug": slug})


class AuthorList(generics.ListCreateAPIView):
    queryset = Author.objects.all()
    serializer_class = AuthorSerializer


class BookViewSet(viewsets.ModelViewSet):
    queryset = Book.objects.all()
    serializer_class = BookSerializer

    @action(detail=True, methods=["post"])
    def publish(self, request, pk=None):
        book = self.get_object()
        book.published = True
        book.save()
        return Response({"ok": True})
