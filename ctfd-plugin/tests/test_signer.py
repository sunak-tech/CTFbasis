from __future__ import annotations

import hashlib
import hmac
import sys
import time
import unittest
from pathlib import Path
from urllib.parse import parse_qs, urlparse

PLUGIN_ROOT = Path(__file__).resolve().parents[1]
if str(PLUGIN_ROOT) not in sys.path:
    sys.path.insert(0, str(PLUGIN_ROOT))

from ctfbasis_sso.signer import (  # noqa: E402
    MIN_NONCE_LEN,
    build_sso_params,
    build_sso_url,
    sanitize_next_path,
)


def _expected_hmac(
    secret: str,
    ctfd_user_id: int,
    username: str,
    timestamp: int,
    nonce: str,
) -> str:
    payload = f"{ctfd_user_id}:{username}:{timestamp}:{nonce}"
    return hmac.new(
        secret.encode("utf-8"),
        payload.encode("utf-8"),
        hashlib.sha256,
    ).hexdigest()


class TestBuildSSOParams(unittest.TestCase):
    def test_hmac_sha256_matches_contract_and_go_backend(self) -> None:
        secret = "super-secret-sso-key-for-testing"
        ctfd_user_id = 123
        username = "player1"
        timestamp = 1730000000
        nonce = "9f86d081884c7d659a2feaa0c55ad015"

        params = build_sso_params(
            secret=secret,
            ctfd_user_id=ctfd_user_id,
            username=username,
            timestamp=timestamp,
            nonce=nonce,
        )

        expected_sig = _expected_hmac(
            secret, ctfd_user_id, username, timestamp, nonce
        )
        # Independently verified via OpenSSL (`openssl dgst -sha256 -hmac`) for
        # key="super-secret-sso-key-for-testing"
        # msg="123:player1:1730000000:9f86d081884c7d659a2feaa0c55ad015"
        known_vector = (
            "ba771586361c97e2e6ff0631fa2f811039111fac0663bd02fc95d40bd1a7c901"
        )
        self.assertEqual(expected_sig, known_vector)
        self.assertEqual(
            params,
            {
                "ctfd_user_id": 123,
                "username": "player1",
                "timestamp": 1730000000,
                "nonce": nonce,
                "signature": known_vector,
            },
        )
        self.assertEqual(len(str(params["signature"])), 64)
        self.assertEqual(params["signature"], str(params["signature"]).lower())

    def test_hmac_sha256_utf8_username_and_secret(self) -> None:
        secret = "秘密のキー-secret"
        username = "選手_α"
        nonce = "abcdef0123456789"
        params = build_sso_params(
            secret=secret,
            ctfd_user_id=7,
            username=username,
            timestamp=1730000123,
            nonce=nonce,
        )
        self.assertEqual(
            params["signature"],
            _expected_hmac(secret, 7, username, 1730000123, nonce),
        )

    def test_auto_generated_nonce_length_and_uniqueness(self) -> None:
        nonces = set()
        for _ in range(50):
            params = build_sso_params(
                secret="test-secret",
                ctfd_user_id=1,
                username="alice",
                timestamp=1730000000,
            )
            nonce = params["nonce"]
            self.assertIsInstance(nonce, str)
            assert isinstance(nonce, str)
            self.assertGreaterEqual(len(nonce), MIN_NONCE_LEN)
            self.assertFalse(any(ch.isspace() for ch in nonce))
            nonces.add(nonce)
        self.assertEqual(len(nonces), 50)

    def test_auto_generated_timestamp_uses_current_time(self) -> None:
        before = int(time.time())
        params = build_sso_params(
            secret="test-secret",
            ctfd_user_id=1,
            username="alice",
            nonce="0123456789abcdef",
        )
        after = int(time.time())
        ts = params["timestamp"]
        self.assertIsInstance(ts, int)
        assert isinstance(ts, int)
        self.assertGreaterEqual(ts, before)
        self.assertLessEqual(ts, after)

    def test_exact_min_nonce_length_is_accepted(self) -> None:
        nonce = "a" * MIN_NONCE_LEN
        params = build_sso_params(
            secret="test-secret",
            ctfd_user_id=1,
            username="alice",
            timestamp=1730000000,
            nonce=nonce,
        )
        self.assertEqual(params["nonce"], nonce)

    def test_invalid_secret_raises_value_error(self) -> None:
        for bad_secret in ("", "   ", "\t\n", None, 123):
            with self.subTest(secret=bad_secret):
                with self.assertRaises(ValueError):
                    build_sso_params(
                        secret=bad_secret,  # type: ignore[arg-type]
                        ctfd_user_id=1,
                        username="alice",
                        timestamp=1730000000,
                        nonce="0123456789abcdef",
                    )

    def test_invalid_ctfd_user_id_raises_value_error(self) -> None:
        for bad_id in (0, -1, -999, True, False, "1", 1.5, None):
            with self.subTest(ctfd_user_id=bad_id):
                with self.assertRaises(ValueError):
                    build_sso_params(
                        secret="test-secret",
                        ctfd_user_id=bad_id,  # type: ignore[arg-type]
                        username="alice",
                        timestamp=1730000000,
                        nonce="0123456789abcdef",
                    )

    def test_invalid_username_raises_value_error(self) -> None:
        for bad_username in ("", "   ", "\n", None, 42):
            with self.subTest(username=bad_username):
                with self.assertRaises(ValueError):
                    build_sso_params(
                        secret="test-secret",
                        ctfd_user_id=1,
                        username=bad_username,  # type: ignore[arg-type]
                        timestamp=1730000000,
                        nonce="0123456789abcdef",
                    )

    def test_invalid_timestamp_raises_value_error(self) -> None:
        for bad_ts in (0, -10, True, False, "1730000000", 1730000000.5):
            with self.subTest(timestamp=bad_ts):
                with self.assertRaises(ValueError):
                    build_sso_params(
                        secret="test-secret",
                        ctfd_user_id=1,
                        username="alice",
                        timestamp=bad_ts,  # type: ignore[arg-type]
                        nonce="0123456789abcdef",
                    )

    def test_invalid_nonce_raises_value_error(self) -> None:
        bad_nonces = [
            "",
            "short",
            "a" * (MIN_NONCE_LEN - 1),
            "a" * MIN_NONCE_LEN + " ",
            " " + "a" * MIN_NONCE_LEN,
            "01234567 89abcdef",
            "01234567\t89abcdef",
            "01234567\n89abcdef",
            "01234567\x0089abcdef",
            "01234567\x7f89abcdef",
            1234567890123456,
        ]
        for bad_nonce in bad_nonces:
            with self.subTest(nonce=bad_nonce):
                with self.assertRaises(ValueError):
                    build_sso_params(
                        secret="test-secret",
                        ctfd_user_id=1,
                        username="alice",
                        timestamp=1730000000,
                        nonce=bad_nonce,  # type: ignore[arg-type]
                    )


class TestSanitizeNextPath(unittest.TestCase):
    def test_allows_whitelisted_paths(self) -> None:
        cases = [
            ("/challenges", "/challenges"),
            (
                "/challenges/550e8400-e29b-41d4-a716-446655440000",
                "/challenges/550e8400-e29b-41d4-a716-446655440000",
            ),
            (
                "/challenges/ABCDEF01-2345-6789-abcd-ef0123456789",
                "/challenges/ABCDEF01-2345-6789-abcd-ef0123456789",
            ),
            ("/instances", "/instances"),
            ("  /challenges  ", "/challenges"),
            (" /instances ", "/instances"),
        ]
        for raw, expected in cases:
            with self.subTest(raw=raw):
                self.assertEqual(sanitize_next_path(raw), expected)

    def test_rejects_open_redirect_traversal_and_malformed_paths(self) -> None:
        invalid_paths = [
            "https://evil.com",
            "http://evil.com/challenges",
            "//evil.com",
            "///evil.com",
            "/challenges/../admin",
            "/challenges/..",
            "/admin",
            "/challenges/abc?x=1",
            "/challenges/abc#frag",
            "/challenges\\evil",
            "/challenges/foo\nbar",
            "/challenges\r\n",
            "/challenges\x00",
            "/challenges\x7f",
            "/challenges/",
            "/challenges/550e8400-e29b-41d4-a716-446655440000/extra",
            "/instances/extra",
            "javascript:alert(1)",
            "",
            "   ",
            None,
            123,
        ]
        for bad_path in invalid_paths:
            with self.subTest(raw=bad_path):
                self.assertIsNone(
                    sanitize_next_path(bad_path)  # type: ignore[arg-type]
                )


class TestBuildSSOUrl(unittest.TestCase):
    def test_trailing_slash_normalization(self) -> None:
        for base_url in (
            "https://portal.example.org",
            "https://portal.example.org/",
            "https://portal.example.org///",
            "  https://portal.example.org/  ",
        ):
            with self.subTest(base_url=base_url):
                url = build_sso_url(
                    base_url=base_url,
                    secret="test-secret",
                    ctfd_user_id=42,
                    username="player42",
                    timestamp=1730000000,
                    nonce="0123456789abcdef",
                )
                parsed = urlparse(url)
                self.assertEqual(parsed.scheme, "https")
                self.assertEqual(parsed.netloc, "portal.example.org")
                self.assertEqual(parsed.path, "/sso")
                qs = parse_qs(parsed.query)
                self.assertEqual(qs["ctfd_user_id"], ["42"])
                self.assertEqual(qs["username"], ["player42"])
                self.assertEqual(qs["timestamp"], ["1730000000"])
                self.assertEqual(qs["nonce"], ["0123456789abcdef"])
                self.assertEqual(
                    qs["signature"],
                    [
                        _expected_hmac(
                            "test-secret",
                            42,
                            "player42",
                            1730000000,
                            "0123456789abcdef",
                        )
                    ],
                )
                self.assertNotIn("next", qs)

    def test_safe_next_included_and_excluded_from_hmac(self) -> None:
        next_target = "/challenges/550e8400-e29b-41d4-a716-446655440000"
        url_without_next = build_sso_url(
            base_url="https://portal.example.org",
            secret="test-secret",
            ctfd_user_id=42,
            username="player42",
            timestamp=1730000000,
            nonce="0123456789abcdef",
        )
        url_with_next = build_sso_url(
            base_url="https://portal.example.org",
            secret="test-secret",
            ctfd_user_id=42,
            username="player42",
            next_path=next_target,
            timestamp=1730000000,
            nonce="0123456789abcdef",
        )
        qs_without = parse_qs(urlparse(url_without_next).query)
        qs_with = parse_qs(urlparse(url_with_next).query)
        self.assertEqual(qs_with["next"], [next_target])
        self.assertEqual(qs_with["signature"], qs_without["signature"])

    def test_unsafe_next_is_omitted(self) -> None:
        for unsafe_next in (
            "https://evil.com",
            "//evil.com",
            "/challenges/../admin",
            "/admin",
            "/challenges/abc?x=1",
            "",
            None,
        ):
            with self.subTest(next_path=unsafe_next):
                url = build_sso_url(
                    base_url="https://portal.example.org",
                    secret="test-secret",
                    ctfd_user_id=42,
                    username="player42",
                    next_path=unsafe_next,
                    timestamp=1730000000,
                    nonce="0123456789abcdef",
                )
                qs = parse_qs(urlparse(url).query)
                self.assertNotIn("next", qs)

    def test_empty_base_url_raises_value_error(self) -> None:
        for bad_base in ("", "   ", "/", "///", None, 123):
            with self.subTest(base_url=bad_base):
                with self.assertRaises(ValueError):
                    build_sso_url(
                        base_url=bad_base,  # type: ignore[arg-type]
                        secret="test-secret",
                        ctfd_user_id=1,
                        username="alice",
                        timestamp=1730000000,
                        nonce="0123456789abcdef",
                    )


if __name__ == "__main__":
    unittest.main()
