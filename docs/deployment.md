# デプロイ手順

## 必要環境

- Ubuntu 22.04 / Debian 12 推奨
- CPU: 2 core 以上
- RAM: 4GB 以上（専用インスタンスを多く使う場合は 8GB 以上推奨）
- Docker Engine 24+ または k3s / k3d の動作環境
- ドメイン + ワイルドカード DNS（`*.challs.example.com` → サーバーIP）

## ローカル開発

```bash
# k3d クラスタ起動
bash scripts/dev-cluster.sh

# 必要マニフェストの適用
bash scripts/init-manifests.sh
```

## 本番デプロイ

```bash
# 1. リポジトリをクローン
git clone https://github.com/sunak-tech/CTFbasis.git
cd CTFbasis

# 2. k3s の初期設定
bash scripts/setup-k3s.sh
```

## 環境変数

| 変数名 | 説明 | 例 |
|---|---|---|
| `BASE_DOMAIN` | ルートドメイン | `challs.example.com` |
| `POSTGRES_HOST` | PostgreSQL ホスト | `postgres` |
| `POSTGRES_PORT` | PostgreSQL ポート | `5432` |
| `POSTGRES_DB` | DB 名 | `ctfbasis` |
| `POSTGRES_USER` | DB ユーザー | `ctfbasis` |
| `POSTGRES_PASSWORD` | DB パスワード | ランダムな文字列 |
| `REDIS_URL` | Redis 接続 URL | `redis://redis.ctf-system.svc.cluster.local:6379` |
| `JWT_SECRET` | JWT 署名キー | 32文字以上のランダム文字列 |
| `JWT_EXPIRE_MINUTES` | アクセストークン有効期限（分） | `60` |
| `JWT_ALGORITHM` | JWT 署名アルゴリズム | `HS256` |
| `INTERNAL_API_TOKEN` | 内部APIトークン | ランダムな文字列 |
| `ALLOWED_ORIGINS` | CORS 許可オリジン | `https://admin.example.com` |
| `REGISTRY_URL` | プライベートレジストリ URL | `registry.internal:5000` |
| `KUBECONFIG` | Kubernetes クライアント設定 | `/etc/rancher/k3s/k3s.yaml` |
| `DEFAULT_TTL_SECONDS` | インスタンスの既定 TTL | `1800` |
| `MAX_INSTANCES_PER_USER` | 1ユーザーあたりの最大起動数 | `3` |
| `TCP_PORT_RANGE_START` / `TCP_PORT_RANGE_END` | TCP 公開ポート範囲 | `30000` / `31000` |
| `SSH_PORT_RANGE_START` / `SSH_PORT_RANGE_END` | SSH 公開ポート範囲 | `32000` / `32767` |
| `PORT` | API の待受ポート | `8080` |
| `IN_CLUSTER` | クラスタ内実行かどうか | `false` |
| `DEBUG` | デバッグモード | `false` |

## アップデート

```bash
git pull
bash scripts/init-manifests.sh
```
