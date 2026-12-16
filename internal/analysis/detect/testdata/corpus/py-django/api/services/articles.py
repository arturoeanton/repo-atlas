from api.models import Article


def get_article(pk):
    return Article.objects.filter(pk=pk).values().first()
