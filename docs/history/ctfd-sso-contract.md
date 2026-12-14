# CTFd SSO連携の契約仕様（旧版アーカイブ v1）

> [!WARNING]
> **アーカイブ文書**: 本ファイルは `nonce` リプレイ防止および `HttpOnly` Refresh Cookie 導入前の旧仕様（v1）です。
> 現行の実装・契約仕様については **[docs/ctfd-sso-contract.md](../ctfd-sso-contract.md)** を参照してください。

## 目的

CTFdでログイン済みのユーザーが、別途CTFbasisにplayerとして自己登録しなくても
そのままCTFbasisを使えるようにするための、CTFbasis側の受け口の仕様。

**このドキュメントが定義するのはCTFbasis側（受け口）のみ。** CTFd側の実装
（Python/Flaskプラグイン、CTFdユーザーがログイン中に押すボタン等）はこのリポジトリの
スコープ外であり、別途この契約に従って実装する必要がある。

## 全体の流れ

1. CTFd上でログイン済みのユーザーが、CTFd側プラグインが用意するリンク/ボタンを押す。
2. CTFd側プラグインが、共有シークレットで署名したパラメータを付与したURLで
   CTFbasisフロントエンドの `/sso` ページへユーザーを遷移させる。
3. CTFbasisフロントエンド (`web/src/app/sso/`) がURLのクエリパラメータを読み取り、
   `POST /api/auth/sso/ctfd` に送信する。
4. CTFbasisバックエンドが署名とタイムスタンプを検証し、対応するユーザーの
   トークンペア（access_token/refresh_token）を返す。初回アクセス時は
   role=player でユーザーを自動作成する。
5. フロントエンドはトークンペアを保存し、`/challenges` へ遷移する。

## URL / パラメータ仕様

CTFd側プラグインは、以下の4つのクエリパラメータを付けて
`https://<ctfbasisのフロントエンド>/sso` へユーザーを遷移させる。

| パラメータ       | 型      | 説明                                   |
| ---------------- | ------- | -------------------------------------- |
| `ctfd_user_id`    | integer | CTFd側のユーザーID                     |
| `username`        | string  | CTFd側のユーザー名（表示名としても使う）|
| `timestamp`       | integer | UNIX時間（秒）。署名生成時刻            |
| `signature`       | string  | 下記の署名アルゴリズムによる16進文字列  |

例:
```
https://ctfbasis.example.com/sso?ctfd_user_id=123&username=player1&timestamp=1730000000&signature=abcdef...
```

## 署名アルゴリズム

署名対象文字列（コロン区切り、3フィールド）:

```
{ctfd_user_id}:{username}:{timestamp}
```

署名方式:

```
signature = HMAC-SHA256(secret, 署名対象文字列) を16進エンコードしたもの
```

`secret` は CTFbasis側の `CTFD_SSO_SECRET` 環境変数と同じ値を、CTFd側プラグインの
設定にも保持しておく必要がある。

Pythonでの実装例（CTFd側プラグイン想定、参考コード）:

```python
import hashlib
import hmac
import time

def build_sso_url(base_url: str, secret: str, ctfd_user_id: int, username: str) -> str:
    timestamp = int(time.time())
    payload = f"{ctfd_user_id}:{username}:{timestamp}"
    signature = hmac.new(secret.encode(), payload.encode(), hashlib.sha256).hexdigest()
    return (
        f"{base_url}/sso?ctfd_user_id={ctfd_user_id}&username={username}"
        f"&timestamp={timestamp}&signature={signature}"
    )
```

## バックエンドAPI

`POST /api/auth/sso/ctfd`（認証不要、`CTFD_SSO_SECRET` 未設定時は常に503）

リクエストボディ（フロントエンドの`/sso`ページがクエリパラメータをそのままJSON化して送る）:

```json
{
  "ctfd_user_id": 123,
  "username": "player1",
  "timestamp": 1730000000,
  "signature": "abcdef..."
}
```

レスポンス（成功時、200）: `/api/auth/login` と同じ `TokenPair` 形式。

```json
{ "access_token": "...", "refresh_token": "..." }
```

エラー:
- `503`: `CTFD_SSO_SECRET` が未設定（SSO機能自体が無効化されている）
- `400`: パラメータ不足
- `401`: 署名不一致、またはタイムスタンプが `CTFD_SSO_MAX_SKEW_SECONDS`
  （デフォルト120秒）を超えて現在時刻とずれている

## ユーザーの扱い

- `users` テーブルに `ctfd_user_id`（nullable, unique）列を追加済み
  （`api/db/migrations/00002_add_ctfd_user_id.sql`）。
- 初回アクセス時、`ctfd_user_id` に一致するユーザーが存在しなければ
  role=player で自動作成する。パスワードはランダム生成し、
  通常の `/api/auth/login`（username+password）ではログインできない
  （SSO経由でのみログイン可能）。
- `username` がCTFbasis側の既存ローカルアカウントと衝突した場合は、
  `<username>_ctfd<ctfd_user_id>` のようなサフィックス付きで一度だけ
  リトライして作成する。
- author/admin への昇格はSSO経由では行われない。必要ならadminが
  `PATCH /api/admin/users/:id/role` で個別に昇格させる。

## 既知の制約・今後の検討事項

- **リプレイ対策はタイムスタンプ許容窓のみ**。厳密なnonce管理（使用済み
  署名の記録・拒否）は今回実装していない。許容窓（デフォルト120秒）以内で
  あれば同じ署名付きURLは繰り返し使える。CTFd側プラグインが生成するURLを
  ユーザー本人以外に共有しない運用を前提とする。
- **TLS必須**。この仕組みは「署名付きURLを知っている＝そのユーザー本人」
  という信頼モデルであり、平文HTTPでは署名やトークンが経路上で盗聴され得る。
  本番運用では必ずHTTPS経由にすること。
- CTFd側プラグイン本体はこのリポジトリでは実装していない。
