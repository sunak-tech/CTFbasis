# デプロイ手順

## 必要環境

- Ubuntu 22.04 / Debian 12 推奨
- CPU: 2 core 以上
- RAM: 4GB 以上（専用インスタンスを多く使う場合は 8GB 以上推奨）
- Docker Engine 24+, Docker Compose v2
- ドメイン + ワイルドカード DNS（`*.challs.example.com` → サーバーIP）

## ローカル開発

```bash
# リポジトリをクローン
git clone https://github.com/sunak-tech/CTFbasis.git
cd CTFbasis

# 環境変数設定
cp .env.example .env

# 起動（API + PostgreSQL + Traefik + Registry）
docker compose up -d
```

## 本番デプロイ

```bash
# 1. リポジトリをクローン
git clone https://github.com/sunak-tech/CTFbasis.git
cd CTFbasis

# 2. 環境変数設定
cp .env.example .env
vim .env   # 各値を本番用に変更

# 3. 起動
docker compose up -d

# 4. DB マイグレーション実行
docker compose exec api goose -dir db/migrations postgres "$DATABASE_URL" up
```

## 環境変数

| 変数名 | 説明 | 例 |
|---|---|---|
| `POSTGRES_HOST` | PostgreSQL ホスト | `postgres` |
| `POSTGRES_DB` | DB 名 | `ctfbasis` |
| `POSTGRES_USER` | DB ユーザー | `ctfbasis` |
| `POSTGRES_PASSWORD` | DB パスワード | ランダムな文字列 |
| `JWT_SECRET` | JWT 署名キー | 32文字以上のランダム文字列 |
| `JWT_EXPIRE_MINUTES` | アクセストークン有効期限（分） | `60` |
| `JWT_ALGORITHM` | JWT 署名アルゴリズム | `HS256` |
| `INTERNAL_API_TOKEN` | 内部APIトークン | ランダムな文字列 |
| `ALLOWED_ORIGINS` | CORS 許可オリジン | `https://admin.example.com` |
| `REGISTRY_URL` | プライベートレジストリ URL | `registry.internal:5000` |

## アップデート

```bash
git pull
docker compose build api
docker compose up -d --no-deps api
```
