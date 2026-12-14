# CTFbasis CTFd SSO Plugin (`ctfbasis_sso`)

CTFd（独立 VM）から CTFbasis ポータルへ、HMAC-SHA256 + 使い捨て `nonce` による SSO ログインを提供する標準 CTFd プラグインです。

仕様の詳細は [CTFd SSO 連携仕様 v2](../docs/ctfd-sso-contract.md) を参照してください。

---

## 概要・アーキテクチャ

```text
[ 参加者ブラウザ ]
   │  1. GET /ctfbasis/login (?next=/challenges/<uuid>)
   ▼
[ CTFd (独立 VM) + ctfbasis_sso プラグイン ]
   │  2. @authed_only 確認 → nonce 生成 & HMAC-SHA256 署名
   │     302 Redirect (Cache-Control: no-store, Pragma: no-cache)
   ▼
[ CTFbasis Portal (/sso) ] ──▶ POST /api/auth/sso/ctfd ──▶ Redis nonce 消費 & HttpOnly Refresh Cookie 発行
```

- **CTFd の DB スキーマや問題タイプを一切変更しません**（標準プラグインとしてマウントするのみ）。
- CTFd はスコアボード・フラグ受付・チーム管理に専念し、動的コンテナ配布は CTFbasis に完全分離できます。
- 提供ルート: `GET /ctfbasis/login`
  - `@authed_only` 保護（未ログイン時は CTFd ログイン画面へ誘導）。
  - 成功時は `Cache-Control: no-store` / `Pragma: no-cache` 付き `302` リダイレクトを返却。
  - `CTFBASIS_PORTAL_URL` または `CTFD_SSO_SECRET` が未設定の場合は Fail-Closed で **`503 Service Unavailable`** を返却。

### ディレクトリ構成

```text
ctfd-plugin/
├── ctfbasis_sso/
│   ├── __init__.py             # Blueprint (/ctfbasis/login)・アセット・ナビバー登録
│   ├── assets/
│   │   └── open_new_tab.js     # /ctfbasis/login リンクへ target="_blank" rel="noopener noreferrer" を自動付与
│   ├── signer.py               # HMAC-SHA256 署名・nonce 生成・next 検証
│   └── config.json             # CTFd プラグインメタデータ（管理画面 Plugins メニュー登録用）
├── tests/                      # Python 標準ライブラリのみのユニットテスト
├── docker-compose.example.yml  # CTFd + プラグイン導入の最小構成例
├── .env.example                # 環境変数テンプレート
└── README.md
```

---

## セットアップ

### 1. 環境変数の準備

[`.env.example`](.env.example) を `.env` にコピーし、CTFbasis 側と一致する値を設定します。

```bash
cd ctfd-plugin
cp .env.example .env
# CTFBASIS_PORTAL_URL と CTFD_SSO_SECRET を編集
```

### 2. プラグインのマウントと起動

新規検証や単体起動には [`docker-compose.example.yml`](docker-compose.example.yml) をそのまま利用できます。

```bash
docker compose -f docker-compose.example.yml --env-file .env up -d
```

既存の CTFd 環境（`docker-compose.yml`）へ組み込む場合は、`ctfd` サービスに以下の読み取り専用マウントと環境変数を追加して再起動してください。

```yaml
services:
  ctfd:
    volumes:
      - ./ctfbasis_sso:/opt/CTFd/CTFd/plugins/ctfbasis_sso:ro
    environment:
      - CTFBASIS_PORTAL_URL=${CTFBASIS_PORTAL_URL}
      - CTFD_SSO_SECRET=${CTFD_SSO_SECRET}
      - CTFBASIS_MENU_TITLE=${CTFBASIS_MENU_TITLE:-Instances}
```

---

## 環境変数

| 変数名 | 必須 | 既定値 | 説明 |
|---|---|---|---|
| `CTFBASIS_PORTAL_URL` | **必須** | — | CTFbasis ポータルのベース URL（例: `https://portal.example.org`。末尾スラッシュは自動正規化） |
| `CTFD_SSO_SECRET` | **必須** | — | CTFbasis API の `CTFD_SSO_SECRET` と完全一致させる共有シークレット（本番は 32 バイト以上のランダム値推奨） |
| `CTFBASIS_MENU_TITLE` | 任意 | `"Instances"` | CTFd ナビゲーションバーに表示するリンク名 |

---

## 使い方

### 1. ナビゲーションバーからの遷移

プラグインを読み込むと、CTFd のナビゲーションバーに **`Instances`**（`CTFBASIS_MENU_TITLE` で変更可能）ボタンが追加されます。ログイン済み参加者がクリックすると **別タブ**（`target="_blank" rel="noopener noreferrer"` 自動付与）で `GET /ctfbasis/login` 経由の SSO ログインが実行され、CTFbasis の `/challenges` が開きます。

### 2. 問題文からのディープリンク（Markdown）

CTFd の各問題説明（Markdown）に `?next=` 付きの相対リンクを記載することで、SSO 認証後に特定のチャレンジ詳細ページやインスタンス一覧へ直接遷移できます。CTFbasis の作問者画面（`/author/challenges` 一覧および `/author/challenges/<id>` の「CTFd 連携リンク」セクション）から Markdown スニペットをワンクリックでコピーできます。通常の Markdown リンクも `open_new_tab.js` により自動で別タブで開くため、CTFd の問題画面を閉じずに操作できます。

```markdown
[環境を起動](/ctfbasis/login?next=/challenges/<challenge-uuid>)
```

起動中インスタンス一覧へ直接遷移させたい場合:

```markdown
[起動中インスタンス一覧](/ctfbasis/login?next=/instances)
```

> `next` はホワイトリスト `^/(challenges(/[0-9a-fA-F-]+)?|instances)$` に一致する相対パスのみ許可されます。不正な値が指定された場合は無視され、`/challenges` へフォールバックします。

---

## ユニットテスト

Python 標準ライブラリ（`unittest`）のみで実行でき、CTFd 本体のインストールは不要です。リポジトリルートから以下を実行してください。

```bash
python3 -m unittest discover -s ctfd-plugin/tests -v
```

---

## セキュリティ運用上の注意

- **リダイレクト応答のキャッシュ禁止**: `GET /ctfbasis/login` は `Cache-Control: no-store` と `Pragma: no-cache` を付与し、ブラウザ・リバースプロキシ・CDN に署名付き URL がキャッシュされることを防ぎます。
- **HTTPS + `COOKIE_SECURE=true` 必須**: 署名付き URL は Redis `nonce` により 1 回限りですが、平文通信で盗聴されると本人より先に消費されるリスクがあります。本番環境では CTFd・CTFbasis の双方を HTTPS 化し、CTFbasis 側で `COOKIE_SECURE=true` を有効にしてください。
- **NTP 時刻同期**: CTFd VM と CTFbasis クラスタノード間で時刻が `±CTFD_SSO_MAX_SKEW_SECONDS`（既定 `120` 秒）以上ずれると認証に失敗します。双方で `chrony` または `systemd-timesyncd` を有効にしてください。
- **オープンリダイレクト対策**: `next` クエリパラメータは HMAC 署名対象外ですが、許可パターン `^/(challenges(/[0-9a-fA-F-]+)?|instances)$` を **CTFd プラグイン側と CTFbasis `/sso` フロントエンド側の双方** で検証し、外部 URL や任意パスへのリダイレクトを遮断します。
- **未設定時 Fail-Closed**: `CTFBASIS_PORTAL_URL` / `CTFD_SSO_SECRET` が未設定のまま稼働した場合でも、不完全なリダイレクトを行わず `503` を返却します。
