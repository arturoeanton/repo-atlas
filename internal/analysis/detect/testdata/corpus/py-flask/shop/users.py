from flask import jsonify
from flask.views import MethodView


class UserAPI(MethodView):
    def get(self, id):
        return jsonify({"id": id})

    def put(self, id):
        return jsonify({"id": id})
