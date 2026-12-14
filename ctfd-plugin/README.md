# CTFbasis CTFd SSO Plugin (`ctfbasis_sso`)

CTFd（独立 VM）から CTFbasis へ HMAC-SHA256 + 使い捨て `nonce` で SSO ログインする標準 CTFd プラグイン。CTFd の DB やチャレンジ型は一切変更しません（契約詳細: [docs/ctfd-sso-contract.md](../docs/ctfd-sso-contract.md)）。

## 構成

```text
ctfd-plugin/
├── ctfbasis_sso/
│   ├── __init__.py             # GET /ctfbasis/login (@authed_only)・ナビバー・アセット登録
│   ├── signer.py               # HMAC-SHA256 署名・nonce 生成・next 検証（標準ライブラリのみ）
│   ├── assets/open_new_tab.js  # /ctfbasis/login リンクへ target="_blank" rel="noopener noreferrer" 自動付与
│   └── config.json             # CTFd 管理画面 Plugins メニュー登録用
├── tests/                      # Python 標準ライブラリ unittest
├── docker-compose.example.yml
└── .env.example
```

## セットアップ

```bash
cd ctfd-plugin
cp .env.example .env   # CTFBASIS_PORTAL_URL / CTFD_SSO_SECRET を編集
docker compose -f docker-compose.example.yml --env-file .env up -d
```

既存 CTFd Compose に組み込む場合は `ctfd` サービスへ以下を追加：

```yaml
volumes:
  - ./ctfbasis_sso:/opt/CTFd/CTFd/plugins/ctfbasis_sso:ro
environment:
  - CTFBASIS_PORTAL_URL=${CTFBASIS_PORTAL_URL}
  - CTFD_SSO_SECRET=${CTFD_SSO_SECRET}
  - CTFBASIS_MENU_TITLE=${CTFBASIS_MENU_TITLE:-Instances}
```

## 環境変数

| 変数名 | 必須 | 既定値 | 説明 |
|---|---|---|---|
| `CTFBASIS_PORTAL_URL` | 必須 | — | CTFbasis ポータル URL（例: `https://portal.example.org`） |
| `CTFD_SSO_SECRET` | 必須 | — | CTFbasis API と同一の共有シークレット（32B 以上推奨） |
| `CTFBASIS_MENU_TITLE` | 任意 | `Instances` | ナビバー表示名 |

## 使い方

- **ナビバー**: `Instances`（`/ctfbasis/login`）から別タブで CTFbasis `/challenges` を開く。
- **問題文ディープリンク（Markdown）**: CTFbasis 作問者画面（`/author/challenges` 一覧・編集画面）からワンクリックコピーして貼る（`open_new_tab.js` により自動で別タブ起動）。
  ```markdown
  [問題環境を開く](/ctfbasis/login?next=/challenges/<challenge-uuid>)
  [起動中インスタンス一覧](/ctfbasis/login?next=/instances)
  ```
  `next` は `^/(challenges(/[0-9a-fA-F-]+)?|instances)$` のみ許可。

## テスト

```bash
python3 -m unittest discover -s ctfd-plugin/tests -v
```

## セキュリティ要点

- 302 応答に `Cache-Control: no-store` / `Pragma: no-cache` を付与し使い捨て URL のキャッシュを防止。
- 未設定時は `503`（Fail-Closed）、未ログイン時は `@authed_only` で CTFd ログインへ誘導。
- 本番は CTFd/CTFbasis 双方で HTTPS + NTP 同期を有効化すること。
