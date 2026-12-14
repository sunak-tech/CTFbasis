from __future__ import annotations

import os

from .signer import build_sso_url


def load(app) -> None:
    """Register the CTFbasis SSO Blueprint, assets, and navbar entry in CTFd."""
    from CTFd.plugins import (
        register_plugin_assets_directory,
        register_plugin_script,
        register_user_page_menu_bar,
    )
    from CTFd.utils.decorators import authed_only
    from CTFd.utils.user import get_current_user
    from flask import Blueprint, abort, redirect, request

    bp = Blueprint("ctfbasis_sso", __name__)

    @bp.route("/ctfbasis/login", methods=["GET"])
    @authed_only
    def ctfbasis_login():
        portal_url = os.environ.get("CTFBASIS_PORTAL_URL", "").strip().rstrip("/")
        sso_secret = os.environ.get("CTFD_SSO_SECRET", "").strip()
        if not portal_url or not sso_secret:
            abort(503, description="CTFbasis SSO is not configured")

        user = get_current_user()
        if user is None:
            abort(401)

        next_path = request.args.get("next")
        target_url = build_sso_url(
            base_url=portal_url,
            secret=sso_secret,
            ctfd_user_id=user.id,
            username=user.name,
            next_path=next_path,
        )

        response = redirect(target_url, code=302)
        response.headers["Cache-Control"] = "no-store"
        response.headers["Pragma"] = "no-cache"
        return response

    app.register_blueprint(bp)

    register_plugin_assets_directory(app, base_path="/plugins/ctfbasis_sso/assets/")
    register_plugin_script("/plugins/ctfbasis_sso/assets/open_new_tab.js")

    menu_title = os.environ.get("CTFBASIS_MENU_TITLE", "Instances").strip() or "Instances"
    register_user_page_menu_bar(title=menu_title, route="/ctfbasis/login")
