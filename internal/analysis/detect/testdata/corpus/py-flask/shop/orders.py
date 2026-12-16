import requests
from flask import Blueprint, jsonify

from shop import repo

bp = Blueprint("orders", __name__, url_prefix="/orders")


@bp.route("/<int:order_id>", methods=["GET", "DELETE"])
def order(order_id):
    return jsonify(repo.get_order(order_id))


@bp.get("/")
def list_orders():
    return jsonify(repo.list_orders())


def notify():
    requests.post("https://hooks.example.com/api/notify", json={})
