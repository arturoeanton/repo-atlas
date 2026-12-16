from django.urls import include, path, re_path
from rest_framework.routers import DefaultRouter

from api.v1 import views

router = DefaultRouter()
router.register(r"books", views.BookViewSet)

urlpatterns = [
    path("articles/<int:pk>/", views.article_detail),
    re_path(r"^tags/(?P<slug>[-\w]+)/$", views.tag_detail),
    path("authors/", views.AuthorList.as_view()),
    path("", include(router.urls)),
]
