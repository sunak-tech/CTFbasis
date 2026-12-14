from __future__ import annotations

import hashlib
import hmac
import os
import sys
import types
import unittest
from functools import wraps
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch
from urllib.parse import parse_qs, urlparse

PLUGIN_ROOT = Path(__file__).resolve().parents[1]
if str(PLUGIN_ROOT) not in sys.path:
    sys.path.insert(0, str(PLUGIN_ROOT))

import ctfbasis_sso  # noqa: E402
from ctfbasis_sso.signer import MIN_NONCE_LEN  # noqa: E402


class _AbortError(Exception):
    def __init__(self, code: int, description: str | None = None) -> None:
        super().__init__(f"HTTP {code}: {description}")
        self.code = code
        self.description = description


class _FakeResponse:
    def __init__(self, location: str, status_code: int) -> None:
        self.location = location
        self.status_code = status_code
        self.headers: dict[str, str] = {}


class _FakeBlueprint:
    def __init__(self, name: str, import_name: str) -> None:
        self.name = name
        self.import_name = import_name
        self.routes: list[tuple[str, tuple[str, ...], object]] = []

    def route(self, rule: str, methods: list[str] | None = None):
        method_tuple = tuple(methods or ("GET",))

        def decorator(func):
            self.routes.append((rule, method_tuple, func))
            return func

        return decorator


class _FakeApp:
    def __init__(self) -> None:
        self.blueprints: list[_FakeBlueprint] = []

    def register_blueprint(self, bp: _FakeBlueprint) -> None:
        self.blueprints.append(bp)


def _make_stub_modules():
    """Build in-memory stubs for flask and CTFd so tests need no third-party deps."""
    state: dict[str, object] = {
        "menu_entries": [],
        "asset_dirs": [],
        "scripts": [],
        "authed_only_calls": 0,
        "authenticated": True,
        "current_user": SimpleNamespace(id=42, name="alice"),
        "request_args": {},
    }

    flask_mod = types.ModuleType("flask")
    flask_mod.Blueprint = _FakeBlueprint  # type: ignore[attr-defined]

    def fake_abort(code: int, description: str | None = None):
        raise _AbortError(code, description)

    def fake_redirect(location: str, code: int = 302) -> _FakeResponse:
        return _FakeResponse(location=location, status_code=code)

    class _RequestProxy:
        @property
        def args(self) -> dict[str, str]:
            return state["request_args"]  # type: ignore[return-value]

    flask_mod.abort = fake_abort  # type: ignore[attr-defined]
    flask_mod.redirect = fake_redirect  # type: ignore[attr-defined]
    flask_mod.request = _RequestProxy()  # type: ignore[attr-defined]

    ctfd_mod = types.ModuleType("CTFd")
    ctfd_plugins_mod = types.ModuleType("CTFd.plugins")
    ctfd_utils_mod = types.ModuleType("CTFd.utils")
    ctfd_decorators_mod = types.ModuleType("CTFd.utils.decorators")
    ctfd_user_mod = types.ModuleType("CTFd.utils.user")

    def fake_register_user_page_menu_bar(title: str, route: str) -> None:
        state["menu_entries"].append((title, route))  # type: ignore[attr-defined]

    def fake_register_plugin_assets_directory(app, base_path: str) -> None:
        state["asset_dirs"].append((app, base_path))  # type: ignore[attr-defined]

    def fake_register_plugin_script(url: str) -> None:
        state["scripts"].append(url)  # type: ignore[attr-defined]

    def fake_authed_only(func):
        @wraps(func)
        def wrapper(*args, **kwargs):
            state["authed_only_calls"] = int(state["authed_only_calls"]) + 1
            if not state["authenticated"]:
                raise _AbortError(302, "login required")
            return func(*args, **kwargs)

        wrapper._authed_only = True  # type: ignore[attr-defined]
        return wrapper

    def fake_get_current_user():
        return state["current_user"]

    ctfd_plugins_mod.register_user_page_menu_bar = (  # type: ignore[attr-defined]
        fake_register_user_page_menu_bar
    )
    ctfd_plugins_mod.register_plugin_assets_directory = (  # type: ignore[attr-defined]
        fake_register_plugin_assets_directory
    )
    ctfd_plugins_mod.register_plugin_script = (  # type: ignore[attr-defined]
        fake_register_plugin_script
    )
    ctfd_decorators_mod.authed_only = fake_authed_only  # type: ignore[attr-defined]
    ctfd_user_mod.get_current_user = fake_get_current_user  # type: ignore[attr-defined]

    ctfd_mod.plugins = ctfd_plugins_mod  # type: ignore[attr-defined]
    ctfd_mod.utils = ctfd_utils_mod  # type: ignore[attr-defined]
    ctfd_utils_mod.decorators = ctfd_decorators_mod  # type: ignore[attr-defined]
    ctfd_utils_mod.user = ctfd_user_mod  # type: ignore[attr-defined]

    modules = {
        "flask": flask_mod,
        "CTFd": ctfd_mod,
        "CTFd.plugins": ctfd_plugins_mod,
        "CTFd.utils": ctfd_utils_mod,
        "CTFd.utils.decorators": ctfd_decorators_mod,
        "CTFd.utils.user": ctfd_user_mod,
    }
    return modules, state


class TestCTFdPlugin(unittest.TestCase):
    def _load_plugin(self, env: dict[str, str]):
        modules, state = _make_stub_modules()
        app = _FakeApp()
        with patch.dict(sys.modules, modules, clear=False):
            with patch.dict(os.environ, env, clear=True):
                ctfbasis_sso.load(app)
        return app, state, modules

    def test_load_registers_blueprint_route_authed_only_and_default_menu(self) -> None:
        app, state, _ = self._load_plugin({})

        self.assertEqual(len(app.blueprints), 1)
        bp = app.blueprints[0]
        self.assertEqual(bp.name, "ctfbasis_sso")
        self.assertEqual(len(bp.routes), 1)
        self.assertEqual(state["asset_dirs"], [(app, "/plugins/ctfbasis_sso/assets/")])
        self.assertEqual(state["scripts"], ["/plugins/ctfbasis_sso/assets/open_new_tab.js"])
        asset_file = PLUGIN_ROOT / "ctfbasis_sso" / "assets" / "open_new_tab.js"
        self.assertTrue(asset_file.is_file(), "open_new_tab.js asset must exist")

        rule, methods, view_func = bp.routes[0]
        self.assertEqual(rule, "/ctfbasis/login")
        self.assertEqual(methods, ("GET",))
        self.assertTrue(getattr(view_func, "_authed_only", False))

        self.assertEqual(state["menu_entries"], [("Instances", "/ctfbasis/login")])

        # Verify @authed_only actually wraps the registered view function.
        state["authenticated"] = False
        with self.assertRaises(_AbortError) as ctx:
            view_func()  # type: ignore[operator]
        self.assertEqual(ctx.exception.code, 302)
        self.assertEqual(state["authed_only_calls"], 1)

    def test_load_uses_custom_menu_title_and_falls_back_on_blank(self) -> None:
        _, state_custom, _ = self._load_plugin(
            {"CTFBASIS_MENU_TITLE": "  CTF Challenges  "}
        )
        self.assertEqual(
            state_custom["menu_entries"], [("CTF Challenges", "/ctfbasis/login")]
        )

        _, state_blank, _ = self._load_plugin({"CTFBASIS_MENU_TITLE": "   "})
        self.assertEqual(
            state_blank["menu_entries"], [("Instances", "/ctfbasis/login")]
        )

    def test_missing_or_blank_config_aborts_503(self) -> None:
        app, _, _ = self._load_plugin({})
        view_func = app.blueprints[0].routes[0][2]

        bad_envs = [
            {},
            {"CTFBASIS_PORTAL_URL": "https://portal.example.org"},
            {"CTFD_SSO_SECRET": "secret-key"},
            {"CTFBASIS_PORTAL_URL": "   ", "CTFD_SSO_SECRET": "secret-key"},
            {"CTFBASIS_PORTAL_URL": "///", "CTFD_SSO_SECRET": "secret-key"},
            {
                "CTFBASIS_PORTAL_URL": "https://portal.example.org",
                "CTFD_SSO_SECRET": "   ",
            },
        ]
        for env in bad_envs:
            with self.subTest(env=env):
                with patch.dict(os.environ, env, clear=True):
                    with self.assertRaises(_AbortError) as ctx:
                        view_func()  # type: ignore[operator]
                self.assertEqual(ctx.exception.code, 503)

    def test_missing_current_user_aborts_401(self) -> None:
        app, state, _ = self._load_plugin({})
        view_func = app.blueprints[0].routes[0][2]
        state["current_user"] = None

        env = {
            "CTFBASIS_PORTAL_URL": "https://portal.example.org",
            "CTFD_SSO_SECRET": "secret-key",
        }
        with patch.dict(os.environ, env, clear=True):
            with self.assertRaises(_AbortError) as ctx:
                view_func()  # type: ignore[operator]
        self.assertEqual(ctx.exception.code, 401)

    def test_redirect_sets_no_cache_headers_and_fresh_valid_signature(self) -> None:
        app, state, _ = self._load_plugin({})
        view_func = app.blueprints[0].routes[0][2]
        state["current_user"] = SimpleNamespace(id=77, name="bob")

        secret = "test-shared-secret-value"
        env = {
            "CTFBASIS_PORTAL_URL": "https://portal.example.org/",
            "CTFD_SSO_SECRET": secret,
        }

        with patch.dict(os.environ, env, clear=True):
            resp1 = view_func()  # type: ignore[operator]
            resp2 = view_func()  # type: ignore[operator]

        self.assertEqual(state["authed_only_calls"], 2)

        nonces = []
        for resp in (resp1, resp2):
            self.assertEqual(resp.status_code, 302)
            self.assertEqual(resp.headers.get("Cache-Control"), "no-store")
            self.assertEqual(resp.headers.get("Pragma"), "no-cache")

            parsed = urlparse(resp.location)
            self.assertEqual(parsed.scheme, "https")
            self.assertEqual(parsed.netloc, "portal.example.org")
            self.assertEqual(parsed.path, "/sso")

            qs = parse_qs(parsed.query)
            self.assertEqual(qs["ctfd_user_id"], ["77"])
            self.assertEqual(qs["username"], ["bob"])
            ts = int(qs["timestamp"][0])
            self.assertGreater(ts, 0)
            nonce = qs["nonce"][0]
            self.assertGreaterEqual(len(nonce), MIN_NONCE_LEN)
            nonces.append(nonce)

            payload = f"77:bob:{ts}:{nonce}"
            expected_sig = hmac.new(
                secret.encode("utf-8"),
                payload.encode("utf-8"),
                hashlib.sha256,
            ).hexdigest()
            self.assertEqual(qs["signature"], [expected_sig])
            self.assertNotIn("next", qs)

        self.assertNotEqual(nonces[0], nonces[1])

    def test_redirect_preserves_safe_next_and_drops_unsafe_next(self) -> None:
        app, state, _ = self._load_plugin({})
        view_func = app.blueprints[0].routes[0][2]
        secret = "test-shared-secret-value"
        env = {
            "CTFBASIS_PORTAL_URL": "https://portal.example.org",
            "CTFD_SSO_SECRET": secret,
        }

        safe_next = "/challenges/550e8400-e29b-41d4-a716-446655440000"
        state["request_args"] = {"next": safe_next}
        with patch.dict(os.environ, env, clear=True):
            resp_safe = view_func()  # type: ignore[operator]
        qs_safe = parse_qs(urlparse(resp_safe.location).query)
        self.assertEqual(resp_safe.status_code, 302)
        self.assertEqual(qs_safe["next"], [safe_next])

        for unsafe_next in (
            "https://evil.com",
            "//evil.com",
            "/challenges/../admin",
            "/admin",
            "/challenges/abc?x=1",
        ):
            with self.subTest(next=unsafe_next):
                state["request_args"] = {"next": unsafe_next}
                with patch.dict(os.environ, env, clear=True):
                    resp_unsafe = view_func()  # type: ignore[operator]
                qs_unsafe = parse_qs(urlparse(resp_unsafe.location).query)
                self.assertEqual(resp_unsafe.status_code, 302)
                self.assertEqual(resp_unsafe.headers.get("Cache-Control"), "no-store")
                self.assertEqual(resp_unsafe.headers.get("Pragma"), "no-cache")
                self.assertNotIn("next", qs_unsafe)


if __name__ == "__main__":
    unittest.main()
