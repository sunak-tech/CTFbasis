# ローカル `k3d` 開発・検証ガイド（`dev-k3d`）

Docker のみで擬似 3 層クラスタ（実測 RAM 約 1.2〜1.5 GB）と `k8s/apps/overlays/dev-k3d` を構築・検証する手順。
ポート範囲: Web `8080`/`8443`、Pwn `30000-30009`、SSH `32000-32009`。

| k3d ノード | 役割 | ラベル / Taint | ポート |
|---|---|---|---|
| `server-0` | Control-Plane (Tier 1) | `control-plane=true:NoSchedule` | 内部のみ |
| `agent-0` | System (Tier 2: API/Web/DB/Redis/Traefik) | `ctf.io/pool=system` | `8080`, `8443` |
| `agent-1` | Challenge (Tier 3: 問題 Pod 専用) | `ctf.io/pool=challenge` + `NoSchedule` Taint | `30000-30009`, `32000-32009` |

## 1. クラスタ起動

```bash
mise use --global k3d kubectl   # 未導入時
bash scripts/dev-cluster.sh
kubectl get nodes -o wide --show-labels
```

合格: 3 ノード `Ready`、`agent-1` にシステム Pod が 0 件。

## 2. ビルド・デプロイ

```bash
# 1. イメージビルド & ローカルレジストリ Push (NEXT_PUBLIC_API_BASE_URL="" で同一オリジン)
docker build -t localhost:5000/ctfbasis/api:dev api && docker push localhost:5000/ctfbasis/api:dev
docker build --build-arg NEXT_PUBLIC_API_BASE_URL= -t localhost:5000/ctfbasis/web:dev web && docker push localhost:5000/ctfbasis/web:dev

# 2. Secret 作成 & dev-k3d 適用（DB マイグレーションは challenge-api 起動時に自動実行: AUTO_MIGRATE=true）
kubectl create namespace ctf-system --dry-run=client -o yaml | kubectl apply -f -
kubectl create secret generic ctfbasis-secrets -n ctf-system --from-literal=POSTGRES_DB=ctfbasis --from-literal=POSTGRES_USER=ctfbasis --from-literal=POSTGRES_PASSWORD=localdev_postgres_pass --from-literal=REDIS_PASSWORD=localdev_redis_pass --from-literal=JWT_SECRET=localdev_jwt_secret_change_me --from-literal=INTERNAL_API_TOKEN=localdev_master_secret_change_me --from-literal=REGISTRY_PUSH_USERNAME= --from-literal=REGISTRY_PUSH_PASSWORD= --from-literal=CTFD_SSO_SECRET=localdev_ctfd_sso_secret_change_me --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -k k8s/apps/overlays/dev-k3d
kubectl rollout status deploy/postgres deploy/redis deploy/challenge-api deploy/web -n ctf-system --timeout=120s

# 3. ヘルス確認
curl -fsS http://portal.127.0.0.1.nip.io:8080/healthz
curl -fsS http://api.127.0.0.1.nip.io:8080/health
```

> 通常起動時は `challenge-api` が組み込み `goose` マイグレーションを自動適用（`AUTO_MIGRATE=true`）するため、手動の `port-forward` + `goose up` は不要。`AUTO_MIGRATE=false` 運用時のみ以下を手動実行する:
> ```bash
> kubectl port-forward -n ctf-system svc/postgres 5432:5432 &
> go run github.com/pressly/goose/v3/cmd/goose@latest -dir api/db/migrations postgres "postgres://ctfbasis:localdev_postgres_pass@127.0.0.1:5432/ctfbasis?sslmode=disable" up
> ```

## 3. テスト用問題起動

Web 問題は `CHOWN` 剥奪のため非 root の `nginxinc/nginx-unprivileged:alpine`（`internal_port=8080`）を使う（[作問ガイド](challenge-authoring-guide.md)）。

```bash
docker build -t ctf-pwn-test:v1 challenge-base-images/pwn-base && docker save ctf-pwn-test:v1 -o /tmp/pwn-test.tar
docker build -t ctf-ssh-test:v1 challenge-base-images/ssh-base && docker save ctf-ssh-test:v1 -o /tmp/ssh-test.tar
docker pull nginxinc/nginx-unprivileged:alpine && docker save nginxinc/nginx-unprivileged:alpine -o /tmp/web-test.tar

PLAYER_JWT=$(curl -sS -X POST http://portal.127.0.0.1.nip.io:8080/api/auth/register -H "Content-Type: application/json" -d '{"username":"admin1","password":"password123"}' | jq -r .access_token)
kubectl exec -n ctf-system deploy/postgres -- psql -U ctfbasis -d ctfbasis -c "UPDATE users SET role='admin' WHERE username='admin1';"
AUTHOR_JWT=$(curl -sS -c /tmp/ctfbasis-cookies.txt -X POST http://portal.127.0.0.1.nip.io:8080/api/auth/login -H "Content-Type: application/json" -d '{"username":"admin1","password":"password123"}' | jq -r .access_token)

PWN_CHALL_ID=$(curl -sS -X POST http://portal.127.0.0.1.nip.io:8080/api/challenges -H "Authorization: Bearer ${AUTHOR_JWT}" -H "Content-Type: application/json" -d '{"title":"pwn-test","description":"test","category":"pwn","difficulty":"easy","type":"pwn"}' | jq -r .id)
curl -sS -X POST "http://portal.127.0.0.1.nip.io:8080/api/challenges/${PWN_CHALL_ID}/artifact" -H "Authorization: Bearer ${AUTHOR_JWT}" -F "internal_port=9999" -F "file=@/tmp/pwn-test.tar" | jq '{id,image,internal_port}'
curl -sS -X POST "http://portal.127.0.0.1.nip.io:8080/api/challenges/${PWN_CHALL_ID}/publish" -H "Authorization: Bearer ${AUTHOR_JWT}" > /dev/null
PWN_INST_ID=$(curl -sS -X POST "http://portal.127.0.0.1.nip.io:8080/api/challenges/${PWN_CHALL_ID}/instances" -H "Authorization: Bearer ${AUTHOR_JWT}" | jq -r .id)

SSH_CHALL_ID=$(curl -sS -X POST http://portal.127.0.0.1.nip.io:8080/api/challenges -H "Authorization: Bearer ${AUTHOR_JWT}" -H "Content-Type: application/json" -d '{"title":"ssh-test","description":"test","category":"misc","difficulty":"easy","type":"ssh"}' | jq -r .id)
curl -sS -X POST "http://portal.127.0.0.1.nip.io:8080/api/challenges/${SSH_CHALL_ID}/artifact" -H "Authorization: Bearer ${AUTHOR_JWT}" -F "internal_port=22" -F "file=@/tmp/ssh-test.tar" | jq '{id,image,internal_port}'
curl -sS -X POST "http://portal.127.0.0.1.nip.io:8080/api/challenges/${SSH_CHALL_ID}/publish" -H "Authorization: Bearer ${AUTHOR_JWT}" > /dev/null
SSH_INST_ID=$(curl -sS -X POST "http://portal.127.0.0.1.nip.io:8080/api/challenges/${SSH_CHALL_ID}/instances" -H "Authorization: Bearer ${AUTHOR_JWT}" | jq -r .id)
```

## 4. セキュリティ境界テスト（6 項目）

1. **ノード隔離**: `kubectl get pods -A -o wide | grep -E "inst-|ctf-shared"` → 全問題 Pod が `agent-1` のみ。
2. **RBAC & Digest 固定**: `PLAYER_JWT` で `/artifact` を叩くと `403`、イメージは `@sha256:` 固定。
3. **NetworkPolicy 遮断**:
   ```bash
   PWN_POD_IP=$(kubectl get pod -n "inst-${PWN_INST_ID}" -o jsonpath='{.items[0].status.podIP}')
   kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c "timeout 3 bash -c 'cat < /dev/null > /dev/tcp/postgres.ctf-system.svc.cluster.local/5432' && echo NG || echo OK:PG"
   kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c "timeout 3 bash -c 'cat < /dev/null > /dev/tcp/redis.ctf-system.svc.cluster.local/6379' && echo NG || echo OK:REDIS"
   kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c "timeout 3 bash -c 'cat < /dev/null > /dev/tcp/${PWN_POD_IP}/9999' && echo NG || echo OK:PEER"
   ```
4. **インスタンス固有 HMAC**: `inst-${SSH_INST_ID}` の `INTERNAL_API_TOKEN` で `inst-${PWN_INST_ID}` へ資格情報 POST → `401`。
5. **Pod Hardening & PSA**: `kubectl exec -n "inst-${PWN_INST_ID}" deploy/challenge -- sh -c 'id; touch /x 2>&1 || true; ls /var/run/secrets/kubernetes.io/serviceaccount 2>&1 || true'` → `uid=1000`・`/` 書込不可・SA トークン不在、`inst-*` に `pod-security.kubernetes.io/enforce=baseline`。
6. **ValidatingAdmissionPolicy**:
   ```bash
   kubectl apply -f k8s/platform/policies/validating-admission-policy.yaml
   kubectl create namespace inst-vap-test
   kubectl -n inst-vap-test run priv --image=alpine:3.20 --overrides='{"spec":{"containers":[{"name":"priv","image":"alpine:3.20","command":["sleep","60"],"securityContext":{"privileged":true}}]}}'   # 拒否されること
   kubectl delete namespace inst-vap-test
   kubectl -n ctf-system run no-sel --image=alpine:3.20 --restart=Never -- sleep 10   # 拒否されること
   ```

## 5. 停止・再開・削除

```bash
k3d cluster stop ctfbasis-dev
k3d cluster start ctfbasis-dev && docker exec k3d-ctfbasis-dev-serverlb nginx -s reload   # 再起動後の NodePort DNS 更新
k3d cluster delete ctfbasis-dev
```
