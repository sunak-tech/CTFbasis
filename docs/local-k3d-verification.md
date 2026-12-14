# ローカル `k3d` クラスタ境界検証手順書（プラン ②-A・標準 CNI）

> [!TIP]
> コマンドブロックはコピー＆ペースト時の折り返しミスを防ぐため、バックスラッシュ連結を避けた 1 行コマンド形式で記載しています。

ローカル Linux マシン上の Docker だけで、CTFbasis の **擬似 3 層クラスタ隔離・Kustomize (`k8s/apps/overlays/dev-k3d`)・脱 `docker.sock`・NetworkPolicy 遮断・Pod ハードニング（PSA `baseline`）・ValidatingAdmissionPolicy** を一気通貫で検証するための手順書です。
（旧 `k8s/system/`・`ctfbasis-env`・ホスト `:8081` 構成は廃止済みであり、現行手順はすべて `k8s/apps/overlays/dev-k3d`（`ctfbasis-secrets`・クラスタ内 `:8080`・`k3d-ctfbasis-reg:5000`）へ一本化されています。）

- **対象構成**: プラン ②-A（k3s 標準 CNI / 監視なし / 実測 RAM: 約 1.2〜1.5 GB）
- **ポート範囲**: Web `8080`/`8443`、Pwn `30000-30009`（10個）、SSH `32000-32009`（10個）
- **関連ドキュメント**: [secure-infra-blueprint.md](secure-infra-blueprint.md) / [challenge-authoring-guide.md](challenge-authoring-guide.md) / [ctfd-sso-contract.md](ctfd-sso-contract.md)

---

## 全体構成（Docker との対比）

`k3d` は **Docker コンテナ 1 つ = k8s の仮想ノード 1 台** として擬似 3 層クラスタを作ります。

| k3d ノード名 | 役割（本番対応） | ラベル / Taint | ポート公開 |
|---|---|---|---|
| `k3d-ctfbasis-dev-server-0` | Control-Plane（Tier 1） | `control-plane=true:NoSchedule`（一般 Pod 禁止） | API 内部のみ |
| `k3d-ctfbasis-dev-agent-0` | System Worker（Tier 2） | Label: `ctf.io/pool=system`（基盤・Traefik・DB・API・Web） | `8080:80`, `8443:443` |
| `k3d-ctfbasis-dev-agent-1` | Challenge Worker（Tier 3） | Label: `ctf.io/pool=challenge`<br>Taint: `ctf.io/pool=challenge:NoSchedule`（問題 Pod 専用） | `30000-30009`, `32000-32009`<br>（`agent:1` 直結） |

> `agent-0` には Taint を付けずラベルのみにすることで、k3s 標準の `traefik` / `local-path-provisioner` が自動で `agent-0` に載り、`agent-1` だけを完全に隔離できます。

---

## Step 0: ツール導入（`k3d` / `kubectl`）

```bash
mise use --global k3d kubectl
k3d version
kubectl version --client
```

---

## Step 1: ミニ 3 層 `k3d` クラスタの起動と確認

### 1.1 クラスタ作成（1 行コマンド）

```bash
bash scripts/dev-cluster.sh
```

### 1.2 状態・メモリ消費の確認

```bash
kubectl get nodes -o wide --show-labels
kubectl describe node k3d-ctfbasis-dev-agent-1 | grep -A3 Taints
kubectl get pods -A -o wide
docker stats --no-stream $(docker ps -q --filter "name=k3d-ctfbasis-dev")
```

- **合格**: 3 ノードすべて `Ready`、`agent-0` に `ctf.io/pool=system`、`agent-1` に `ctf.io/pool=challenge` + `NoSchedule` Taint が付き、**`agent-1` にシステム Pod が 1 つも載っていない**こと。

---

## Step 2: `k8s/apps/overlays/dev-k3d` デプロイ & マイグレーション

> ローカルアクセス用の Traefik `IngressRoute`（`portal.127.0.0.1.nip.io` / `api.127.0.0.1.nip.io`、`entryPoints: [web]`）は **`k8s/apps/overlays/dev-k3d/ingressroutes.yaml` のみに完全隔離** されており、`base/`・`prod-proxmox/` には一切混入しません。

### 2.1 `api` / `web` イメージをビルドしてローカルレジストリへ Push

ホストの Docker デーモンは `localhost:5000` への平文 HTTP Push を自動許可するため、`localhost:5000` 宛てで Push します（クラスタ内ノードからは同一レジストリを `k3d-ctfbasis-reg:5000/ctfbasis/{api,web}:dev` としてそのまま Pull できます）。

```bash
docker build -t localhost:5000/ctfbasis/api:dev api && docker push localhost:5000/ctfbasis/api:dev
docker build --build-arg NEXT_PUBLIC_API_BASE_URL=http://api.127.0.0.1.nip.io:8080 -t localhost:5000/ctfbasis/web:dev web && docker push localhost:5000/ctfbasis/web:dev
```

### 2.2 統一 Secret (`ctfbasis-secrets`) 作成と `dev-k3d` 一括適用

```bash
kubectl create namespace ctf-system --dry-run=client -o yaml | kubectl apply -f -
kubectl create secret generic ctfbasis-secrets -n ctf-system --from-literal=POSTGRES_DB=ctfbasis --from-literal=POSTGRES_USER=ctfbasis --from-literal=POSTGRES_PASSWORD=localdev_postgres_pass --from-literal=REDIS_PASSWORD=localdev_redis_pass --from-literal=JWT_SECRET=localdev_jwt_secret_change_me --from-literal=INTERNAL_API_TOKEN=localdev_master_secret_change_me --from-literal=REGISTRY_PUSH_USERNAME= --from-literal=REGISTRY_PUSH_PASSWORD= --from-literal=CTFD_SSO_SECRET= --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -k k8s/apps/overlays/dev-k3d
kubectl rollout status deployment/postgres deployment/redis deployment/challenge-api deployment/web -n ctf-system --timeout=120s
kubectl get pods,svc,ingressroute -n ctf-system -o wide
```

> `postgres` / `redis`（`REDIS_PASSWORD` 設定により `--requirepass` 認証有効）/ `challenge-api`（クラスタ内 `:8080`、ConfigMap は `dev-k3d/patch-dev.yaml` で `COOKIE_SECURE=false` 等を適用）/ `web` 全 4 Pod が `1/1 Running` かつ `NODE` 列が `k3d-ctfbasis-dev-agent-0` であることを確認します。

### 2.3 DB マイグレーション & ローカル `IngressRoute` 疎通確認

```bash
# 別ターミナルで postgres をポートフォワードして goose 適用（終わったら Ctrl+C で終了）
kubectl port-forward -n ctf-system svc/postgres 5432:5432 &
go run github.com/pressly/goose/v3/cmd/goose@latest -dir api/db/migrations postgres "postgres://ctfbasis:localdev_postgres_pass@127.0.0.1:5432/ctfbasis?sslmode=disable" up

# ローカル IngressRoute 経由で API / Web 疎通確認
curl -i http://api.127.0.0.1.nip.io:8080/health
curl -i http://portal.127.0.0.1.nip.io:8080/healthz
curl -I http://portal.127.0.0.1.nip.io:8080
```

- **合格**: `api /health` と `portal /healthz` が `200 OK {"status":"ok"}`、`portal /` が `307 Temporary Redirect` (`/challenges`) を返す。

### 2.4 テスト用イメージ作成・JWT 取得・問題起動（1 行コマンド）

> [!NOTE]
> Web 問題は `capabilities.drop: ["ALL"]` で起動するため、標準の `nginx:alpine`（起動時に `chown` を実行）ではなく非 root 対応の `nginxinc/nginx-unprivileged:alpine`（ポート `8080`）を使用します（詳細は [challenge-authoring-guide.md](challenge-authoring-guide.md) を参照）。
> また、`POST /api/auth/register`・`/api/auth/login` は JSON で `access_token` のみを返し、リフレッシュトークンは `HttpOnly` Cookie (`ctfbasis_refresh_token`) で配布します。

```bash
# 1. テスト用イメージ 3 種を tar 化
docker build -t ctf-pwn-test:v1 challenge-base-images/pwn-base && docker save ctf-pwn-test:v1 -o /tmp/pwn-test.tar
docker build -t ctf-ssh-test:v1 challenge-base-images/ssh-base && docker save ctf-ssh-test:v1 -o /tmp/ssh-test.tar
docker pull nginxinc/nginx-unprivileged:alpine && docker save nginxinc/nginx-unprivileged:alpine -o /tmp/web-test.tar

# 2. ユーザー登録（初回は role=player。PLAYER_JWT は Test 2 の 403 確認に使う）
PLAYER_JWT=$(curl -sS -X POST http://api.127.0.0.1.nip.io:8080/api/auth/register -H "Content-Type: application/json" -d '{"username":"admin1","password":"password123"}' | jq -r .access_token)

# 3. DB で admin に昇格し、再ログインして AUTHOR_JWT を取得（-c で HttpOnly Refresh Cookie も検証可能）
kubectl exec -n ctf-system deploy/postgres -- psql -U ctfbasis -d ctfbasis -c "UPDATE users SET role='admin' WHERE username='admin1';"
AUTHOR_JWT=$(curl -sS -c /tmp/ctfbasis-cookies.txt -X POST http://api.127.0.0.1.nip.io:8080/api/auth/login -H "Content-Type: application/json" -d '{"username":"admin1","password":"password123"}' | jq -r .access_token)

# 4. Pwn 問題の作成 -> tar アップロード -> 公開 -> インスタンス起動
PWN_CHALL_ID=$(curl -sS -X POST http://api.127.0.0.1.nip.io:8080/api/challenges -H "Authorization: Bearer ${AUTHOR_JWT}" -H "Content-Type: application/json" -d '{"title":"pwn-test","description":"test","category":"pwn","difficulty":"easy","type":"pwn"}' | jq -r .id)
curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${PWN_CHALL_ID}/artifact" -H "Authorization: Bearer ${AUTHOR_JWT}" -F "internal_port=9999" -F "file=@/tmp/pwn-test.tar" | jq '{id,image,internal_port}'
curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${PWN_CHALL_ID}/publish" -H "Authorization: Bearer ${AUTHOR_JWT}" > /dev/null
PWN_INST_ID=$(curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${PWN_CHALL_ID}/instances" -H "Authorization: Bearer ${AUTHOR_JWT}" | jq -r .id)

# 5. SSH 問題の作成 -> tar アップロード -> 公開 -> インスタンス起動
SSH_CHALL_ID=$(curl -sS -X POST http://api.127.0.0.1.nip.io:8080/api/challenges -H "Authorization: Bearer ${AUTHOR_JWT}" -H "Content-Type: application/json" -d '{"title":"ssh-test","description":"test","category":"misc","difficulty":"easy","type":"ssh"}' | jq -r .id)
curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${SSH_CHALL_ID}/artifact" -H "Authorization: Bearer ${AUTHOR_JWT}" -F "internal_port=22" -F "file=@/tmp/ssh-test.tar" | jq '{id,image,internal_port}'
curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${SSH_CHALL_ID}/publish" -H "Authorization: Bearer ${AUTHOR_JWT}" > /dev/null
SSH_INST_ID=$(curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${SSH_CHALL_ID}/instances" -H "Authorization: Bearer ${AUTHOR_JWT}" | jq -r .id)

# 6. Web (web_private) 問題の作成 -> tar アップロード -> 公開 -> インスタンス起動
WEB_CHALL_ID=$(curl -sS -X POST http://api.127.0.0.1.nip.io:8080/api/challenges -H "Authorization: Bearer ${AUTHOR_JWT}" -H "Content-Type: application/json" -d '{"title":"web-test","description":"test","category":"web","difficulty":"easy","type":"web_private"}' | jq -r .id)
curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${WEB_CHALL_ID}/artifact" -H "Authorization: Bearer ${AUTHOR_JWT}" -F "internal_port=8080" -F "file=@/tmp/web-test.tar" | jq '{id,image,internal_port}'
curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${WEB_CHALL_ID}/publish" -H "Authorization: Bearer ${AUTHOR_JWT}" > /dev/null
WEB_INST_ID=$(curl -sS -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${WEB_CHALL_ID}/instances" -H "Authorization: Bearer ${AUTHOR_JWT}" | jq -r .id)

echo "PWN=${PWN_INST_ID} SSH=${SSH_INST_ID} WEB=${WEB_INST_ID}"
```

---

## Step 3: 6 つのセキュリティ境界テスト（プラン ②-A）

### Test 1: 3 層ノード隔離（問題 Pod が `agent-1` のみに載るか）

```bash
kubectl get pods -A -o wide | grep -E "inst-|ctf-shared"
kubectl get svc -A | grep NodePort
kubectl get svc -n "inst-${PWN_INST_ID}" challenge -o jsonpath='{.spec.externalTrafficPolicy}{"\n"}'
```

- **合格**: 全問題 Pod が `k3d-ctfbasis-dev-agent-1` で `Running`、`NodePort` が `30000-30009` / `32000-32009`、`externalTrafficPolicy` が `Local`。

### Test 2: 脱 `docker.sock`・`@sha256:` Digest 固定・`player` 拒否

```bash
curl -i -X POST "http://api.127.0.0.1.nip.io:8080/api/challenges/${PWN_CHALL_ID}/artifact" -H "Authorization: Bearer ${PLAYER_JWT}" -F "internal_port=9999" -F "file=@/tmp/pwn-test.tar"
```

- **合格**: Step 2.4 の `image` が `k3d-ctfbasis-reg:5000/challenges/<ID>@sha256:<64文字hex>` であり、`PLAYER_JWT` でのアップロードが `HTTP/1.1 403 Forbidden`。

### Test 3: 問題コンテナ内からの横展開遮断（NetworkPolicy）

`dev-k3d` ではクラスタ内 `ctf-system` の `postgres:5432`・`redis:6379` および他 `inst-*` Pod への通信が遮断され、SSH Pod の Egress は `challenge-api:8080` と DNS のみ許可されていることを確認します。

```bash
PWN_POD_IP=$(kubectl get pod -n "inst-${PWN_INST_ID}" -o jsonpath='{.items[0].status.podIP}')
kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c 'timeout 3 bash -c "cat < /dev/null > /dev/tcp/postgres.ctf-system.svc.cluster.local/5432" && echo "NG: PG REACHABLE" || echo "OK: PG BLOCKED"'
kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c 'timeout 3 bash -c "cat < /dev/null > /dev/tcp/redis.ctf-system.svc.cluster.local/6379" && echo "NG: REDIS REACHABLE" || echo "OK: REDIS BLOCKED"'
kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c "timeout 3 bash -c 'cat < /dev/null > /dev/tcp/${PWN_POD_IP}/9999' && echo 'NG: OTHER POD REACHABLE' || echo 'OK: OTHER POD BLOCKED'"
kubectl describe networkpolicy -n "inst-${SSH_INST_ID}" challenge
```

- **合格**: `postgres:5432`・`redis:6379`・他 `inst-*` Pod IP がすべて `OK: ... BLOCKED`、SSH Pod の Egress は `app=challenge-api` / `Port: 8080/TCP`（および DNS）のみ許可。

### Test 4: インスタンス固有 HMAC トークンの他インスタンス拒否

```bash
TOKEN_A=$(kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- printenv INTERNAL_API_TOKEN)
curl -i -X POST "http://api.127.0.0.1.nip.io:8080/internal/instances/${PWN_INST_ID}/credentials" -H "Content-Type: application/json" -H "X-Internal-Token: ${TOKEN_A}" -d '{"username":"ctf","password":"hacked"}'
curl -i -X POST "http://api.127.0.0.1.nip.io:8080/internal/instances/${SSH_INST_ID}/credentials" -H "Content-Type: application/json" -H "X-Internal-Token: localdev_master_secret_change_me" -d '{"username":"ctf","password":"hacked"}'
```

- **合格**: 両方とも `HTTP/1.1 401 Unauthorized`。

### Test 5: シェル奪取後の行動制限（Pod Hardening & PSA `baseline`）

```bash
kubectl exec -n "inst-${PWN_INST_ID}" deploy/challenge -- sh -c 'id; touch /root_write_test 2>&1 || true; touch /tmp/ok_test && echo "/tmp write OK"; ls /var/run/secrets/kubernetes.io/serviceaccount 2>&1 || true'
kubectl get ns "inst-${PWN_INST_ID}" --show-labels
```

- **合格**: `uid=1000(ctf)`、`/` 書込不可 (`Read-only file system`)、`/tmp` 書込可、`serviceaccount` 不在、かつ `inst-*` Namespace に `pod-security.kubernetes.io/enforce=baseline` が付与されていること。

### Test 6: `ValidatingAdmissionPolicy` ガードレール（特権/危険設定 & `nodeSelector` 必須）

標準 CNI の `k3d` では Cilium CRD が無いため `validating-admission-policy.yaml` を直接適用します（Cilium 導入済みなら `kubectl apply -k k8s/platform/policies`）。

```bash
kubectl apply -f k8s/platform/policies/validating-admission-policy.yaml
kubectl create namespace inst-vap-test
kubectl -n inst-vap-test run priv-escape --image=alpine:3.20 --overrides='{"spec":{"containers":[{"name":"priv-escape","image":"alpine:3.20","command":["sleep","60"],"securityContext":{"privileged":true}}]}}'
kubectl -n inst-vap-test run cap-escape --image=alpine:3.20 --overrides='{"spec":{"automountServiceAccountToken":false,"containers":[{"name":"cap-escape","image":"alpine:3.20","command":["sleep","60"],"securityContext":{"capabilities":{"add":["SYS_ADMIN"]}}}]}}'
kubectl delete namespace inst-vap-test
kubectl -n ctf-system run no-selector-test --image=alpine:3.20 --restart=Never -- sleep 10
```

- **合格**: `priv-escape` および `cap-escape` が `deny-privileged-challenge-pods` で拒否され、`no-selector-test` が `require-system-pool-selector` で拒否される。

---

## Step 4: 停止・再開・完全削除（後片付け）

```bash
k3d cluster stop ctfbasis-dev
k3d cluster start ctfbasis-dev
k3d cluster delete ctfbasis-dev
rm -f /tmp/pwn-test.tar /tmp/ssh-test.tar /tmp/web-test.tar /tmp/ctfbasis-cookies.txt
```
