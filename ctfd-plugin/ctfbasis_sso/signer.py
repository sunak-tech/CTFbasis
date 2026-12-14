from __future__ import annotations

import hashlib
import hmac
import re
import secrets
import time
from urllib.parse import urlencode

MIN_NONCE_LEN = 16
SAFE_NEXT_RE = re.compile(r"^/(challenges(/[0-9a-fA-F-]+)?|instances)$")


def sanitize_next_path(raw: str | None) -> str | None:
    """Validate and normalize an optional post-SSO redirect path.

    Only relative paths matching SAFE_NEXT_RE are accepted so protocol-relative
    URLs, external URLs, path traversal, backslashes, query/fragment injection,
    and control characters are strictly rejected.
    """
    if not isinstance(raw, str):
        return None
    if any(ord(ch) < 0x20 or ord(ch) == 0x7F for ch in raw):
        return None
    candidate = raw.strip()
    if not candidate or SAFE_NEXT_RE.fullmatch(candidate) is None:
        return None
    return candidate


def build_sso_params(
    secret: str,
    ctfd_user_id: int,
    username: str,
    *,
    timestamp: int | None = None,
    nonce: str | None = None,
) -> dict[str, str | int]:
    """Build and HMAC-SHA256-sign query parameters for CTFbasis /sso."""
    if not isinstance(secret, str) or not secret.strip():
        raise ValueError("secret must be a non-empty string")
    if (
        not isinstance(ctfd_user_id, int)
        or isinstance(ctfd_user_id, bool)
        or ctfd_user_id <= 0
    ):
        raise ValueError("ctfd_user_id must be a positive integer")
    if not isinstance(username, str) or not username.strip():
        raise ValueError("username must be a non-empty string")

    if timestamp is None:
        ts = int(time.time())
    else:
        if (
            not isinstance(timestamp, int)
            or isinstance(timestamp, bool)
            or timestamp <= 0
        ):
            raise ValueError("timestamp must be a positive integer")
        ts = timestamp

    if nonce is None:
        nonce_val = secrets.token_hex(16)
    else:
        if (
            not isinstance(nonce, str)
            or len(nonce) < MIN_NONCE_LEN
            or any(ch.isspace() or ord(ch) < 0x20 or ord(ch) == 0x7F for ch in nonce)
        ):
            raise ValueError(
                f"nonce must be at least {MIN_NONCE_LEN} non-whitespace characters"
            )
        nonce_val = nonce

    payload = f"{ctfd_user_id}:{username}:{ts}:{nonce_val}"
    signature = hmac.new(
        secret.encode("utf-8"),
        payload.encode("utf-8"),
        hashlib.sha256,
    ).hexdigest()

    return {
        "ctfd_user_id": ctfd_user_id,
        "username": username,
        "timestamp": ts,
        "nonce": nonce_val,
        "signature": signature,
    }


def build_sso_url(
    base_url: str,
    secret: str,
    ctfd_user_id: int,
    username: str,
    *,
    next_path: str | None = None,
    timestamp: int | None = None,
    nonce: str | None = None,
) -> str:
    """Build a signed CTFbasis /sso redirect URL with an optional safe next path."""
    if not isinstance(base_url, str) or not base_url.strip():
        raise ValueError("base_url must be a non-empty string")
    normalized_base = base_url.strip().rstrip("/")
    if not normalized_base:
        raise ValueError("base_url must be a non-empty string")

    params = build_sso_params(
        secret=secret,
        ctfd_user_id=ctfd_user_id,
        username=username,
        timestamp=timestamp,
        nonce=nonce,
    )

    safe_next = sanitize_next_path(next_path)
    if safe_next is not None:
        params["next"] = safe_next

    return f"{normalized_base}/sso?{urlencode(params)}"
