# CTFd SSO 連携仕様 v2

- **関連**: [docs/README.md](README.md) / [ctfd-plugin/README.md](../ctfd-plugin/README.md)
- **同梱実装**: [`ctfd-plugin/ctfbasis_sso/`](../ctfd-plugin/ctfbasis_sso/)（署名ロジック: `signer.py`）

## 1. 認証フロー

1. ログイン済み CTFd ユーザーが `/ctfbasis/login`（任意で `?next=...`）へアクセス。
2. プラグインが使い捨て `nonce`（16 文字以上）を生成し、HMAC-SHA256 署名付きで `https://<portal>/sso?...` へ `302` リダイレクト（`Cache-Control: no-store`, `Pragma: no-cache`）。
3. CTFbasis フロントエンド（`web/src/app/sso/sso-handler.tsx`）が `credentials: "include"` で `POST /api/auth/sso/ctfd` へ送信（StrictMode 二重送信は `useRef` 抑止）。
4. API が署名・時刻ズレ・Redis 原子的 `nonce` を検証し、`access_token`（JSON）＋ `ctfbasis_refresh_token`（`HttpOnly` Cookie）を発行。
5. フロントエンドが `next`（検証済み許可パス、既定 `/challenges`）へ遷移。

## 2. クエリパラメータ（`/sso`）

| パラメータ | 必須 | 条件 | 備考 |
|---|---|---|---|
| `ctfd_user_id` | 必須 | 正の整数 (`> 0`) | CTFd ユーザー ID |
| `username` | 必須 | 非空文字列 | 表示名（初回自動作成時に使用） |
| `timestamp` | 必須 | 正の整数 (`> 0`) | UNIX 秒（許容幅 `±CTFD_SSO_MAX_SKEW_SECONDS`、既定 `120` 秒） |
| `nonce` | 必須 | 16 文字以上・空白なし | 使い捨て乱数（例: `secrets.token_hex(16)`） |
| `signature` | 必須 | 小文字 64 文字 hex | 下記 HMAC-SHA256 |
| `next` | 任意 | `^/(challenges(/[0-9a-fA-F-]+)?\|instances)$` | 署名対象外。プラグイン・フロント双方で検証し不正値は `/challenges` へフォールバック |

### 署名計算

```text
signature = hex(HMAC-SHA256(CTFD_SSO_SECRET, "{ctfd_user_id}:{username}:{timestamp}:{nonce}"))
```

## 3. リプレイ防止（Redis & Fail-Closed）

```text
SET sso:nonce:<nonce> 1 NX EX <2 * CTFD_SSO_MAX_SKEW_SECONDS + 60>
```

- 既定 TTL: `300` 秒（署名許容幅 `240` 秒より長く保持）。
- 既使用 `nonce` → **`401 Unauthorized`**（`"sso nonce already used"`）。
- Redis 未接続／障害 → **Fail-Closed で `503 Service Unavailable`**。

## 4. バックエンド API（`POST /api/auth/sso/ctfd`）

- **Request**: `{"ctfd_user_id": 123, "username": "player1", "timestamp": 1730000000, "nonce": "...", "signature": "..."}`
- **Response (`200 OK`)**: `{"access_token": "<JWT>"}`（`refresh_token` は JSON 非出力）＋ `Set-Cookie`:
  - `ctfbasis_refresh_token=<JWT>; Path=/api/auth; HttpOnly; SameSite=Lax; Max-Age=604800`（`COOKIE_SECURE=true` 時は `Secure` 付与）
- **Errors**: `400`（形式不正・`nonce < 16`）/ `401`（期限切れ・署名不一致・`nonce` 再利用）/ `403`（`admin`・`author` アカウントの SSO 拒否）/ `404`（`ADMIN_HOST` からの呼び出し拒否）/ `503`（`CTFD_SSO_SECRET` 未設定・Redis 障害）

## 5. ユーザー管理・運用要件

- 初回アクセス時に `role=player`・ランダムパスワード（SSO 専用）で自動作成。ローカル名衝突時は `<username>_ctfd<id>` で 1 回リトライ。
- `admin` / `author` アカウントは `POST /api/auth/sso/ctfd` で常に `403 Forbidden` となり、`admin.*`（Cloudflare Access 2FA 保護）からパスワードログインする。また `ADMIN_HOST` 上からの `SSOCTFd` 呼び出しも `404 Not Found` で拒否される（運営アカウント作成は `/admin` または `BOOTSTRAP_ADMIN_*`）。
- 本番は **HTTPS（`COOKIE_SECURE=true`）**・**NTP 同期**・**Redis 稼働**・**`ALLOWED_ORIGINS` 明示** が必須。
