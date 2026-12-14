# CTFd SSO 連携の契約仕様（v2: `nonce` リプレイ防止 + `HttpOnly` Refresh Cookie）

- **文書バージョン**: 2.0（現行仕様）
- **更新日**: 2026-12-14
- **旧版アーカイブ**: [history/ctfd-sso-contract.md](history/ctfd-sso-contract.md)（`nonce` 導入前・非推奨）

---

## 目的

CTFd でログイン済みのユーザーが、別途 CTFbasis に `player` として自己登録しなくてもそのまま CTFbasis を利用できるようにするための、CTFd プラグインと CTFbasis 側（受け口）の契約仕様。

本契約に準拠した標準 CTFd プラグイン実装は本リポジトリ内の [`ctfd-plugin/ctfbasis_sso/`](../ctfd-plugin/ctfbasis_sso/) に同梱されている（導入・運用手順は [`ctfd-plugin/README.md`](../ctfd-plugin/README.md) を参照）。独自に CTFd 側プラグインを実装する場合も本契約に従うこと。

---

## 全体の流れ

1. CTFd 上でログイン済みのユーザーが、CTFd 側プラグイン（`GET /ctfbasis/login`）が用意するナビバーボタンまたは問題文中の Markdown リンク（任意の `?next=...` 付き）を押す。
2. CTFd 側プラグインが、暗号論的にランダムな `nonce`（16 文字以上）を生成し、共有シークレット（`CTFD_SSO_SECRET`）で HMAC-SHA256 署名した 5 つの必須クエリパラメータ（およびホワイトリスト検証済みの任意 `next` パラメータ）を付与した URL へ、`Cache-Control: no-store` / `Pragma: no-cache` 付き `302` で遷移させる（`https://<CTFbasis ポータル>/sso?...`）。
3. CTFbasis フロントエンド（`web/src/app/sso/sso-handler.tsx`）が URL クエリパラメータを読み取り、`credentials: "include"` 付きで `POST /api/auth/sso/ctfd` へ JSON 送信する（React StrictMode の二重送信は `useRef` で抑止）。
4. CTFbasis バックエンド（`api/internal/handler/auth.go`）が以下を順に検証する：
   - `CTFD_SSO_SECRET` 設定済みチェック
   - パラメータ必須チェック（`nonce` は 16 文字以上）
   - タイムスタンプ許容幅チェック（`±CTFD_SSO_MAX_SKEW_SECONDS`、既定 120 秒）
   - HMAC-SHA256 署名検証（定数時間比較）
   - Redis による原子的 `nonce` 消費（`SET sso:nonce:<nonce> 1 NX EX <ttl>`、障害時は **Fail-Closed `503`**、使用済みは **`401`**）
5. 初回アクセス時は `role=player` でユーザーを自動作成する。
6. バックエンドは JSON で `{"access_token": "..."}` を返し、同時に `ctfbasis_refresh_token` を **`HttpOnly` Cookie** で設定する。
7. フロントエンドは `access_token` を保持し、ホワイトリスト検証を通過した `next` が指定されていればそのパスへ、未指定または不正な場合は `/challenges` へ遷移する。

---

## URL / クエリパラメータ仕様

CTFd 側プラグインは、以下の **5 つの必須クエリパラメータ**（および任意の `next` パラメータ）を付与して `https://<CTFbasis フロントエンド>/sso` へユーザーを遷移させる。

| パラメータ | 型 | 必須条件 | 説明 |
|---|---|---|---|
| `ctfd_user_id` | integer | 必須・正の整数 (`> 0`) | CTFd 側のユーザー ID |
| `username` | string | 必須・非空文字列 | CTFd 側のユーザー名（表示名としても利用） |
| `timestamp` | integer | 必須・正の整数 (`> 0`) | UNIX 時間（秒）。署名生成時刻 |
| `nonce` | string | **必須・16 文字以上** | リクエストごとに使い捨てのランダム文字列（例: `secrets.token_hex(16)` の 32 文字 hex） |
| `signature` | string | 必須・非空文字列 | 下記の HMAC-SHA256 署名（小文字 16 進 64 文字） |
| `next` | string | 任意（ホワイトリスト一致時のみ有効） | SSO 完了後の遷移先相対パス。**HMAC 署名対象外**。許可パターンは `^/(challenges(/[0-9a-fA-F-]+)?|instances)$` のみ（例: `/challenges/<challenge-uuid>`, `/instances`）。オープンリダイレクト防止のため CTFd プラグイン側および CTFbasis `/sso` フロントエンド側の双方で検証し、不正値は無視して `/challenges` へフォールバックする |

例:

```text
https://portal.example.org/sso?ctfd_user_id=123&username=player1&timestamp=1730000000&nonce=9f86d081884c7d659a2feaa0c55ad015&signature=abcdef...&next=%2Fchallenges%2F550e8400-e29b-41d4-a716-446655440000
```

---

## 署名アルゴリズム

署名対象文字列（コロン `:` 区切り、4 フィールド）:

```text
{ctfd_user_id}:{username}:{timestamp}:{nonce}
```

署名方式:

```text
signature = hex(HMAC-SHA256(CTFD_SSO_SECRET, "{ctfd_user_id}:{username}:{timestamp}:{nonce}"))
```

- `CTFD_SSO_SECRET` は CTFbasis バックエンドの環境変数 `CTFD_SSO_SECRET` と完全一致させること（本番では 32 バイト以上のランダム値を推奨）。
- 16 進エンコードは小文字（Python `hexdigest()` / Go `hex.EncodeToString()` 互換）。
- 任意パラメータ `next` は HMAC ペイロードに含めない（`/api/auth/sso/ctfd` にも送信せず、CTFd プラグインと `/sso` フロントエンドの双方でホワイトリスト検証する）。

### Python での実装例（標準実装: [`ctfd-plugin/ctfbasis_sso/signer.py`](../ctfd-plugin/ctfbasis_sso/signer.py)）

```python
import hashlib
import hmac
import secrets
import time
from urllib.parse import urlencode


def build_sso_url(base_url: str, secret: str, ctfd_user_id: int, username: str) -> str:
    timestamp = int(time.time())
    # 128-bit 以上の暗号論的乱数（32 文字 hex >= 必須 16 文字）
    nonce = secrets.token_hex(16)
    payload = f"{ctfd_user_id}:{username}:{timestamp}:{nonce}"
    signature = hmac.new(secret.encode("utf-8"), payload.encode("utf-8"), hashlib.sha256).hexdigest()
    query = urlencode(
        {
            "ctfd_user_id": ctfd_user_id,
            "username": username,
            "timestamp": timestamp,
            "nonce": nonce,
            "signature": signature,
        }
    )
    return f"{base_url.rstrip('/')}/sso?{query}"
```

---

## リプレイ防止仕様（Redis `SET ... NX EX` & Fail-Closed）

署名検証通過後、バックエンドは Redis に以下の原子的コマンドを実行して `nonce` を 1 回限り消費する：

```text
SET sso:nonce:<nonce> 1 NX EX <ttl>
```

- **TTL 計算式**: `2 * CTFD_SSO_MAX_SKEW_SECONDS + 60` 秒
  - `CTFD_SSO_MAX_SKEW_SECONDS` の既定値は `120` 秒のため、既定 TTL は **`300` 秒**。
  - タイムスタンプ許容幅（`-maxSkew` 〜 `+maxSkew` の計 `2 * maxSkew` 秒）より必ず 60 秒長く保持するため、有効期限内の同一 URL リプレイを完全に遮断できる。
- **既に消費済みの `nonce`**: Redis の `SET ... NX` が `false`（未セット）を返した場合、**`401 Unauthorized`**（`"sso nonce already used"`）で拒否する。
- **Redis 障害時・未接続時の挙動（Fail-Closed）**:
  - `NonceStore` 未初期化または Redis への接続・コマンド実行エラー時は、リプレイ防止を保証できないため **Fail-Closed として `503 Service Unavailable`** を返し、認証を拒否する（`REDIS_URL` / `REDIS_PASSWORD` の疎通が必須）。

---

## バックエンド API 仕様

### エンドポイント

`POST /api/auth/sso/ctfd`（認証不要、`CTFD_SSO_SECRET` 未設定時は常に `503`）

### リクエストボディ（JSON）

```json
{
  "ctfd_user_id": 123,
  "username": "player1",
  "timestamp": 1730000000,
  "nonce": "9f86d081884c7d659a2feaa0c55ad015",
  "signature": "abcdef..."
}
```

### レスポンス（成功時: `200 OK`）

レスポンス JSON には **`access_token` のみ** を含める（`refresh_token` は JSON へ出力しない）：

```json
{
  "access_token": "<JWT access token>"
}
```

同時に、`Set-Cookie` ヘッダでリフレッシュトークンを **`HttpOnly` Cookie** として配布する：

| Cookie 属性 | 設定値 |
|---|---|
| Name | `ctfbasis_refresh_token` |
| Value | `<JWT refresh token>`（`token_type: "refresh"`） |
| `HttpOnly` | `true` |
| `SameSite` | `Lax` |
| `Path` | `/api/auth` |
| `Secure` | 環境変数 `COOKIE_SECURE`（未設定時は `!DEBUG`。本番 `true`、ローカル HTTP 開発 `false`） |
| `Max-Age` | `604800`（7 日間） |

> 以降のトークン更新は `POST /api/auth/refresh`（`credentials: "include"` で同 Cookie を自動送信）、ログアウトは `POST /api/auth/logout`（同一属性・`Max-Age=-1` で Cookie を破棄）を使用する。

### エラー応答一覧

| ステータス | 発生条件 |
|---|---|
| `400 Bad Request` | JSON 不正、必須フィールド不足（`ctfd_user_id <= 0`, `username == ""`, `timestamp <= 0`, `signature == ""`）、または `len(nonce) < 16` |
| `401 Unauthorized` | タイムスタンプのズレが `CTFD_SSO_MAX_SKEW_SECONDS` 超過、HMAC-SHA256 署名不一致、または **`nonce` が既に使用済み** |
| `503 Service Unavailable` | `CTFD_SSO_SECRET` が未設定（SSO 無効）、または **Redis 障害／未接続により `nonce` 検証が実行不能（Fail-Closed）** |

---

## ユーザーの扱い

- `users` テーブルに `ctfd_user_id`（nullable, unique）列を保持している（`api/db/migrations/00002_add_ctfd_user_id.sql`）。
- 初回アクセス時、`ctfd_user_id` に一致するユーザーが存在しなければ `role=player` で自動作成する。パスワードはランダム生成するため、通常の `/api/auth/login`（username + password）ではログインできない（SSO 専用）。
- `username` が CTFbasis 側の既存ローカルアカウントと衝突した場合は、`<username>_ctfd<ctfd_user_id>` のサフィックス付きで 1 度だけリトライして作成する。
- `author` / `admin` への昇格は SSO 経由では行われない。必要に応じて `admin` が管理画面 `/admin` または `PATCH /api/admin/users/:id/role` で昇格させる。

---

## セキュリティ運用上の注意

- **TLS（HTTPS）必須**: 署名付き URL は `nonce` により 1 回限りとなったが、経路上で盗聴されると本人より先に消費される恐れがある。本番環境では必ず HTTPS（`COOKIE_SECURE=true`）で運用すること。
- **リダイレクトのキャッシュ禁止**: CTFd プラグインの `302` リダイレクト応答には必ず `Cache-Control: no-store` および `Pragma: no-cache` を付与し、ブラウザやプロキシに署名付き URL がキャッシュされるのを防ぐこと。
- **オープンリダイレクト防止（`next` 二重検証）**: `next` パラメータは HMAC 署名対象外であるため、CTFd プラグイン側・CTFbasis `/sso` フロントエンド側の双方で `^/(challenges(/[0-9a-fA-F-]+)?|instances)$` の厳格なホワイトリスト検証を行い、許可外パスは必ず `/challenges` へフォールバックすること。
- **時刻同期**: CTFd VM と CTFbasis クラスタノードの双方で NTP（`chrony` / `systemd-timesyncd`）を有効にし、時刻ズレによる認証失敗を防ぐこと。
- **Redis 可用性**: `nonce` 検証は Fail-Closed のため、本番では Redis（`k8s/apps/base/redis.yaml`、`--requirepass` 認証推奨）の稼働と `REDIS_URL` / `REDIS_PASSWORD` の整合を維持すること。
- **別ドメイン運用**: `ALLOW_SELF_REGISTER=false`（本番既定）と併用する場合、`ALLOWED_ORIGINS` にポータルのオリジン（例: `https://portal.example.org`）を明示指定し、CORS `AllowCredentials: true` と整合させること。
