from django.db import connection
from django.http import JsonResponse

from .models import Order, Product


def search(request):
    q = request.GET.get("q", "")
    with connection.cursor() as cursor:
        cursor.execute("SELECT id, name FROM catalog_product WHERE name LIKE '%%%s%%'" % q)
        rows = cursor.fetchall()
    return JsonResponse({"rows": rows})


def latest(request):
    items = Product.objects.filter(price__gt=0).order_by("-created_at")[:10]
    return JsonResponse({"n": len(items)})


def checkout(request):
    order = Order.objects.create(customer_id=request.user.customer.id)
    return JsonResponse({"id": order.id})
