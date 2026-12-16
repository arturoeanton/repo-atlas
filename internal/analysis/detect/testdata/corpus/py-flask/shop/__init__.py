from flask import Flask

from shop.orders import bp as orders_bp
from shop.users import UserAPI


def create_app():
    app = Flask(__name__)
    app.register_blueprint(orders_bp, url_prefix="/api/orders")
    app.add_url_rule("/users/<int:id>", view_func=UserAPI.as_view("user"))
    return app
