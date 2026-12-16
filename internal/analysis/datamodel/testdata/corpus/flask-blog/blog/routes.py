from flask import Blueprint, request

from . import db
from .models import BlogPost, User

bp = Blueprint("blog", __name__)


@bp.route("/posts")
def posts():
    return {"n": BlogPost.query.count()}


@bp.route("/register", methods=["POST"])
def register():
    u = User(username=request.form["u"], email=request.form["e"], password=request.form["p"])
    db.session.add(u)
    db.session.commit()
    return {"id": u.id}
