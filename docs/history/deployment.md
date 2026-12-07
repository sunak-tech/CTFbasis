# デプロイ手順

> ⚠️ **[2026-11-15 注記] 本ドキュメントの一部記述は初期時点のものです（履歴保持のため残しています）。現在の実コードとの主な差異：**
> - `k8s/system/` には現在 `challenge-api` や `web` の Deployment マニフェストが未配置です（Step 1 で追加予定）。
> - `k8s/system/postgres.yaml` が参照する Secret キー名（`db`, `user`, `password`）と、下表の環境変数名（`POSTGRES_DB` 等）に不整合があります。
> - 環境変数には新たに `CONNECT_HOST`, `INTERNAL_API_BASE_URL`, `CLEANUP_INTERVAL_SECONDS`, `CTFD_SSO_SECRET`, `CTFD_SSO_MAX_SKEW_SECONDS` が追加されており、`PORT` のデフォルト値は `8080` です。詳細は [status-and-security-audit.md](status-and-security-audit.md) を参照してください。

## 必要環境

- Ubuntu 22.04 / Debian 12 推奨
- CPU: 2 core 以上
- RAM: 4 GB 以上（専用インスタンスを多く使う場合は 8 GB 以上推奨）
- ドメイン + ワイルドカード DNS (`*.challs.example.com` → サーバー IP)

## ローカル開発 (k3d)

```bash
# k3d インストール
curl -s https://raw.githubusercontent.com/k3d-io/k3d/main/install.sh | bash

# クラスタ起動（NodePort 範囲を公開）
k3d cluster create ctfbasis \
  --port "30000-31000:30000-31000@loadbalancer" \
  --port "32000-32767:32000-32767@loadbalancer" \
  --port "80:80@loadbalancer" \
  --port "443:443@loadbalancer"

# マニフェスト適用
kubectl apply -f k8s/system/namespace.yaml
kubectl apply -f k8s/system/
kubectl apply -f k8s/shared/
```

## 本番デプロイ (k3s)

```bash
# 1. リポジトリをクローン
git clone https://github.com/sunak-tech/CTFbasis.git
cd CTFbasis

# 2. k3s インストール
curl -sfL https://get.k3s.io | sh -

# 3. kubectl 設定
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml

# 4. マニフェスト適用
kubectl apply -f k8s/system/namespace.yaml
kubectl apply -f k8s/system/
kubectl apply -f k8s/shared/

# 5. 環境変数を Secret として登録
kubectl create secret generic ctfbasis-env \
  --from-env-file=.env \
  -n ctf-system
```

## アップデート

```bash
git pull
kubectl apply -f k8s/system/
kubectl apply -f k8s/shared/
# API Pod を再起動
kubectl rollout restart deployment/challenge-api -n ctf-system
```

## 環境変数一覧

`.env.example` をコピーして `.env` を作成してください。

| 変数名 | 説明 | 例 |
|---|---|---|
| `BASE_DOMAIN` | ルートドメイン | `challs.example.com` |
| `POSTGRES_HOST` | PostgreSQL ホスト | `postgres.ctf-system.svc.cluster.local` |
| `POSTGRES_PORT` | PostgreSQL ポート | `5432` |
| `POSTGRES_DB` | DB 名 | `ctfbasis` |
| `POSTGRES_USER` | DB ユーザー | `ctfbasis` |
| `POSTGRES_PASSWORD` | DB パスワード | ランダムな文字列 |
| `JWT_SECRET` | JWT 署名キー | 32 文字以上のランダム文字列 |
| `JWT_EXPIRE_MINUTES` | アクセストークン有効期限（分） | `1440` |
| `JWT_ALGORITHM` | JWT 署名アルゴリズム | `HS256` |
| `INTERNAL_API_TOKEN` | 内部 API トークン（コンテナ→API 通信用） | ランダムな文字列 |
| `ALLOWED_ORIGINS` | CORS 許可オリジン | `https://admin.example.com` |
| `REGISTRY_URL` | プライベートレジストリ URL | `registry.ctf-system.svc.cluster.local:5000` |
| `KUBECONFIG` | Kubernetes クライアント設定パス | `/etc/rancher/k3s/k3s.yaml` |
| `DEFAULT_TTL_SECONDS` | インスタンスの既定 TTL（秒） | `1800` |
| `MAX_INSTANCES_PER_USER` | 1 ユーザーあたりの最大同時起動数 | `3` |
| `TCP_PORT_RANGE_START` / `TCP_PORT_RANGE_END` | TCP 公開ポート範囲 | `30000` / `31000` |
| `SSH_PORT_RANGE_START` / `SSH_PORT_RANGE_END` | SSH 公開ポート範囲 | `32000` / `32767` |
| `PORT` | API の待受ポート | `8000` |
| `IN_CLUSTER` | k3s クラスタ内から実行するか | `true` |
| `DEBUG` | デバッグログ有効化 | `false` |

> `REDIS_URL` は現在 Go コードで未使用です。`k8s/system/redis.yaml` は将来の cleanup worker / キューに向けて配置していますが、現時点では不要です。
