"""用户登录 API - 用户名 + 密码验证"""

from flask import Blueprint, jsonify, request

import config

bp = Blueprint("auth", __name__)


@bp.route("/api/login", methods=["POST"])
def login():
    data = request.get_json(silent=True) or {}
    username = (data.get("username") or "").strip()
    password = (data.get("password") or "").strip()
    if not username:
        return jsonify({"error": "用户名不能为空"}), 400
    if not password:
        return jsonify({"error": "密码不能为空"}), 400

    expected_password = config.USERS.get(username)
    if expected_password is None or password != expected_password:
        return jsonify({"error": "用户名或密码错误"}), 401

    return jsonify({"user_id": username, "username": username, "status": "ok"})
