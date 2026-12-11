# ローカル `k3d` クラスタ境界検証手順書（プラン ②-A・標準 CNI）

＝＝＝＝＝＝＝注意！！コマンドはバックスラッシュを除いた１行のものを実行すること。mdに貼ってあるコマンドをそのままはるとめんどくさいときがある。＝＝＝＝＝＝＝＝＝＝＝＝＝

ローカル Linux マシン上の Docker だけで、CTFbasis の **擬似 3層クラスタ隔離・NetworkPolicy 遮断・脱 `docker.sock`・Pod ハードニング・Admission ガードレール** を段階的に検証するための手順書です。

- **対象構成**: プラン ②-A（k3s 標準 CNI / 監視なし / 目安 RAM: 2.5〜3.5 GB）
- **ポート範囲**: Web `8080`/`8443`、ローカル API `8081`、Pwn `30000-30009`（10個）、SSH `32000-32009`（10個）
- **関連ドキュメント**: [secure-infra-blueprint.md](secure-infra-blueprint.md)

---

## 全体構成（Docker との対比）

`k3d` は **Docker コンテナ 1 つ = k8s の仮想ノード 1 台** として擬似 3層クラスタを作ります。

| k3d ノード名 | 役割（本番対応） | ラベル / Taint | ポート公開 |
|---|---|---|---|
| `k3d-ctfbasis-dev-server-0` | Control-Plane（Tier 1） | `control-plane=true:NoSchedule`（一般 Pod 禁止） | API 内部のみ |
| `k3d-ctfbasis-dev-agent-0` | System Worker（Tier 2） | Label: `ctf.io/pool=system`（基盤・Traefik・DB・Registry） | `8080:80`, `8443:443` |
| `k3d-ctfbasis-dev-agent-1` | Challenge Worker（Tier 3） | Label: `ctf.io/pool=challenge`<br>Taint: `ctf.io/pool=challenge:NoSchedule`（問題 Pod 専用） | `30000-30009`, `32000-32009`<br>（`agent:1` 直結） |

> `agent-0` には Taint を付けずラベルのみにすることで、k3s 標準の `coredns` / `traefik` が自動で `agent-0` に載り、`agent-1` だけを完全に隔離できます。

---

## Step 0: ツール導入（`k3d` / `kubectl`）

```bash
mise use --global k3d kubectl
k3d version
kubectl version --client
```

---

## Step 1: ミニ 3層 `k3d` クラスタの起動と確認

### 1.1 クラスタ作成（1 行コマンド）

```bash
k3d cluster create ctfbasis-dev --servers 1 --agents 2 --registry-create k3d-ctfbasis-reg:0.0.0.0:5000 --port "8080:80@loadbalancer" --port "8443:443@loadbalancer" --port "30000-30009:30000-30009@agent:1" --port "32000-32009:32000-32009@agent:1" --k3s-node-label "ctf.io/pool=system@agent:0" --k3s-node-label "ctf.io/pool=challenge@agent:1" --k3s-arg "--node-taint=node-role.kubernetes.io/control-plane=true:NoSchedule@server:0" --k3s-arg "--node-taint=ctf.io/pool=challenge:NoSchedule@agent:1"
```

### 1.2 状態・メモリ消費の確認（見るべきコマンドと意味）

```bash
# 1. ノード一覧・状態・IP・ラベル確認
kubectl get nodes -o wide --show-labels

# 2. 問題ノード (agent-1) の立入禁止札 (Taint) を確認
kubectl describe node k3d-ctfbasis-dev-agent-1 | grep -A3 Taints

# 3. 全 Namespace の Pod 一覧と配置先ノード (NODE 列) を確認
kubectl get pods -A -o wide

# 4. Docker コンテナとしての実体とメモリ消費を確認
docker ps --filter "name=k3d-ctfbasis-dev"
docker stats --no-stream $(docker ps -q --filter "name=k3d-ctfbasis-dev")
```

| コマンド | 意味（Docker 換算） | Step 1 の合格ライン |
|---|---|---|
| `kubectl get nodes -o wide --show-labels` | クラスタ内の仮想サーバー一覧 | 3ノードすべて `Ready`、`agent-0` に `ctf.io/pool=system`、`agent-1` に `ctf.io/pool=challenge` |
| `kubectl describe node ... \| grep Taints` | そのノードに通常 Pod を入れない制限確認 | `ctf.io/pool=challenge:NoSchedule` が表示される |
| `kubectl get pods -A -o wide` | 全稼働コンテナ (`docker ps -a` 相当) と配置先 | `coredns`・`traefik` 等が `agent-0` にあり、**`agent-1` に 1 つも載っていない** |
| `docker stats --no-stream ...` | ホスト上の実メモリ消費量 | 合計 1〜2 GB 前後で安定している |

---

## Step 2: 基盤マニフェスト投入 & ローカル API 準備

### 2.1 `ctf-system` / `ctf-shared` のデプロイ

```bash
kubectl apply -f k8s/system/namespace.yaml
kubectl apply -f k8s/shared/namespace.yaml
kubectl create secret generic ctfbasis-env -n ctf-system --from-literal=db=ctfbasis --from-literal=user=ctfbasis --from-literal=password=localdev_postgres_pass
kubectl apply -f k8s/system/
kubectl apply -f k8s/shared/
kubectl get pods,svc,networkpolicy -n ctf-system -o wide
```

> `postgres` / `redis` / `registry` がすべて `Running` かつ `NODE` 列が `k3d-ctfbasis-dev-agent-0` であることを確認します。

### 2.2 ローカル検証用 `api/.env` と DB マイグレーション・API 起動

1. `k3d` の kubeconfig を書き出す：
   ```bash
   k3d kubeconfig get ctfbasis-dev > /tmp/k3d-ctfbasis.yaml
   ```
2. `postgres` をローカル API から叩くため別ターミナルでポートフォワードし、ホスト側から `k3d-ctfbasis-reg` を引けるよう `/etc/hosts` に 1 行追加する（ホスト Push とクラスタ内 Pull で同じレジストリ名を使うため）：
   ```bash
   kubectl port-forward -n ctf-system svc/postgres 5432:5432 &
   echo "127.0.0.1 k3d-ctfbasis-reg" | sudo tee -a /etc/hosts
   ```
3. `.env.example` を `api/.env` にコピーし（`go run ./cmd/server` はカレントディレクトリの `.env` を読むため）、以下をローカル `k3d` 用に変更する（**`.env` はコミットしないこと**）：
   ```dotenv
   DEBUG=true
   BASE_DOMAIN=127.0.0.1.nip.io
   CONNECT_HOST=127.0.0.1
   POSTGRES_HOST=127.0.0.1
   POSTGRES_PORT=5432
   POSTGRES_DB=ctfbasis
   POSTGRES_USER=ctfbasis
   POSTGRES_PASSWORD=localdev_postgres_pass
   REGISTRY_URL=k3d-ctfbasis-reg:5000
   REGISTRY_INSECURE=true
   KUBECONFIG=/tmp/k3d-ctfbasis.yaml
   IN_CLUSTER=false
   DEFAULT_RUNTIME_CLASS=none
   CHALLENGE_NODE_POOL=challenge
   ALLOW_SELF_REGISTER=true
   TCP_PORT_RANGE_START=30000
   TCP_PORT_RANGE_END=30009
   SSH_PORT_RANGE_START=32000
   SSH_PORT_RANGE_END=32009
   INTERNAL_API_TOKEN=localdev_master_secret_change_me
   PORT=8081
   ```
   > ※ ホストの `8080` は k3d ロードバランサが使用するため、ローカル起動の Go API は `PORT=8081` を指定します。
4. `goose` で DB マイグレーション（`00001`〜`00003` の `+goose Up` のみ）を適用し、API を起動する：
   ```bash
   go run github.com/pressly/goose/v3/cmd/goose@latest -dir api/db/migrations postgres "postgres://ctfbasis:localdev_postgres_pass@127.0.0.1:5432/ctfbasis?sslmode=disable" up
   cd api && go run ./cmd/server
   ```

### 2.3 テスト用イメージ作成・JWT 取得・問題起動（1 行コマンド）

別ターミナルで上から順に実行すると、Step 3 の全テストで使う **Pwn / SSH / Web (`web_private`) の 3 種インスタンス**が揃います（`jq` が無い場合は末尾の `| jq -r ...` を外して出力 JSON から手動コピー）。

```bash
# 1. テスト用イメージ 3 種を tar 化（pwn-base / ssh-base / web 用 nginx）
docker build -t ctf-pwn-test:v1 challenge-base-images/pwn-base && docker save ctf-pwn-test:v1 -o /tmp/pwn-test.tar
docker build -t ctf-ssh-test:v1 challenge-base-images/ssh-base && docker save ctf-ssh-test:v1 -o /tmp/ssh-test.tar
docker pull nginx:alpine && docker save nginx:alpine -o /tmp/web-test.tar

# 2. ユーザー登録（初回は role=player。この PLAYER_JWT は Test 2 の 403 確認に使う）
PLAYER_JWT=$(curl -sS -X POST http://127.0.0.1:8081/api/auth/register -H "Content-Type: application/json" -d '{"username":"admin1","password":"password123"}' | jq -r .access_token)

# 3. DB で admin に昇格し、再ログインして AUTHOR_JWT を取得（ローカル psql 不要）
kubectl exec -n ctf-system deploy/postgres -- psql -U ctfbasis -d ctfbasis -c "UPDATE users SET role='admin' WHERE username='admin1';"
AUTHOR_JWT=$(curl -sS -X POST http://127.0.0.1:8081/api/auth/login -H "Content-Type: application/json" -d '{"username":"admin1","password":"password123"}' | jq -r .access_token)

# 4. Pwn 問題の作成 -> tar アップロード -> 公開 -> インスタンス起動
PWN_CHALL_ID=$(curl -sS -X POST http://127.0.0.1:8081/api/challenges -H "Authorization: Bearer ${AUTHOR_JWT}" -H "Content-Type: application/json" -d '{"title":"pwn-test","description":"test","category":"pwn","difficulty":"easy","type":"pwn"}' | jq -r .id)
curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${PWN_CHALL_ID}/artifact" -H "Authorization: Bearer ${AUTHOR_JWT}" -F "internal_port=9999" -F "file=@/tmp/pwn-test.tar" | jq '{id,image,internal_port}'
curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${PWN_CHALL_ID}/publish" -H "Authorization: Bearer ${AUTHOR_JWT}" > /dev/null
PWN_INST_ID=$(curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${PWN_CHALL_ID}/instances" -H "Authorization: Bearer ${AUTHOR_JWT}" | jq -r .id)

# 5. SSH 問題の作成 -> tar アップロード -> 公開 -> インスタンス起動
SSH_CHALL_ID=$(curl -sS -X POST http://127.0.0.1:8081/api/challenges -H "Authorization: Bearer ${AUTHOR_JWT}" -H "Content-Type: application/json" -d '{"title":"ssh-test","description":"test","category":"misc","difficulty":"easy","type":"ssh"}' | jq -r .id)
curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${SSH_CHALL_ID}/artifact" -H "Authorization: Bearer ${AUTHOR_JWT}" -F "internal_port=22" -F "file=@/tmp/ssh-test.tar" | jq '{id,image,internal_port}'
curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${SSH_CHALL_ID}/publish" -H "Authorization: Bearer ${AUTHOR_JWT}" > /dev/null
SSH_INST_ID=$(curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${SSH_CHALL_ID}/instances" -H "Authorization: Bearer ${AUTHOR_JWT}" | jq -r .id)

# 6. Web (web_private) 問題の作成 -> tar アップロード -> 公開 -> インスタンス起動
WEB_CHALL_ID=$(curl -sS -X POST http://127.0.0.1:8081/api/challenges -H "Authorization: Bearer ${AUTHOR_JWT}" -H "Content-Type: application/json" -d '{"title":"web-test","description":"test","category":"web","difficulty":"easy","type":"web_private"}' | jq -r .id)
curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${WEB_CHALL_ID}/artifact" -H "Authorization: Bearer ${AUTHOR_JWT}" -F "internal_port=80" -F "file=@/tmp/web-test.tar" | jq '{id,image,internal_port}'
curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${WEB_CHALL_ID}/publish" -H "Authorization: Bearer ${AUTHOR_JWT}" > /dev/null
WEB_INST_ID=$(curl -sS -X POST "http://127.0.0.1:8081/api/challenges/${WEB_CHALL_ID}/instances" -H "Authorization: Bearer ${AUTHOR_JWT}" | jq -r .id)

# 取得できた ID を確認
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

- **合格**: Pwn / SSH / Web すべての問題 Pod が `Running` で `NODE` 列が `k3d-ctfbasis-dev-agent-1`（`agent-0` / `server-0` に 0 件）。`NodePort` が `30000-30009` / `32000-32009` に収まり、`externalTrafficPolicy` が `Local` と出力される。

### Test 2: 脱 `docker.sock`・`@sha256:` Digest 固定・`player` 拒否

Step 2.3 の 4〜6 で返った `image` が `k3d-ctfbasis-reg:5000/challenges/<ID>@sha256:<64文字hex>` であることを確認し、さらに `player` ロールで拒否されることを検証します。

```bash
curl -i -X POST "http://127.0.0.1:8081/api/challenges/${PWN_CHALL_ID}/artifact" -H "Authorization: Bearer ${PLAYER_JWT}" -F "internal_port=9999" -F "file=@/tmp/pwn-test.tar"
```

- **合格**: `docker.sock` なしで Push された `@sha256:` イメージから Pod が起動しており、`PLAYER_JWT` でのアップロードは `HTTP/1.1 403 Forbidden` になる。

### Test 3: 問題コンテナ内からの横展開遮断（NetworkPolicy）

SSH Pod の中から基盤（PostgreSQL / Registry）と別プレイヤーの Pwn Pod へ接続試行します（`/dev/tcp` を使うため `bash` で実行）。

```bash
PWN_POD_IP=$(kubectl get pod -n "inst-${PWN_INST_ID}" -o jsonpath='{.items[0].status.podIP}')

kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c 'timeout 3 bash -c "cat < /dev/null > /dev/tcp/postgres.ctf-system.svc.cluster.local/5432" && echo "NG: PG REACHABLE" || echo "OK: PG BLOCKED"'
kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c 'timeout 3 bash -c "cat < /dev/null > /dev/tcp/registry.ctf-system.svc.cluster.local/5000" && echo "NG: REG REACHABLE" || echo "OK: REG BLOCKED"'
kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- bash -c "timeout 3 bash -c 'cat < /dev/null > /dev/tcp/${PWN_POD_IP}/9999' && echo 'NG: OTHER POD REACHABLE' || echo 'OK: OTHER POD BLOCKED'"

# SSH Pod の NetworkPolicy が ctf-system 内の app=challenge-api TCP:8080 のみに絞られていることを確認
kubectl describe networkpolicy -n "inst-${SSH_INST_ID}" challenge
```

- **合格**: 上 3 つがすべて `OK: ... BLOCKED` になり、`kubectl describe networkpolicy` の Egress に `app=challenge-api` / `Port: 8080/TCP` のみ表示される（ポート無制限の `ctf-system` 許可がないこと）。

### Test 4: インスタンス固有 HMAC トークンの他インスタンス拒否

SSH Pod 内の環境変数 `INTERNAL_API_TOKEN`（このインスタンス専用に派生されたトークン）を抜き取り、別のインスタンス ID に対してパスワード上書き API を叩きます。

```bash
TOKEN_A=$(kubectl exec -n "inst-${SSH_INST_ID}" deploy/challenge -- printenv INTERNAL_API_TOKEN)

# 別インスタンス ID (PWN_INST_ID 等) へ送信 -> 401
curl -i -X POST "http://127.0.0.1:8081/internal/instances/${PWN_INST_ID}/credentials" -H "Content-Type: application/json" -H "X-Internal-Token: ${TOKEN_A}" -d '{"username":"ctf","password":"hacked"}'

# マスターシークレット生値で送信 -> これも 401
curl -i -X POST "http://127.0.0.1:8081/internal/instances/${SSH_INST_ID}/credentials" -H "Content-Type: application/json" -H "X-Internal-Token: localdev_master_secret_change_me" -d '{"username":"ctf","password":"hacked"}'
```

- **合格**: 両方とも `HTTP/1.1 401 Unauthorized` が返る。

### Test 5: シェル奪取後の行動制限（Pod Hardening）

Pwn Pod 内でユーザー権限・ファイル書き込み・K8s ServiceAccount トークン有無を確認します。

```bash
kubectl exec -n "inst-${PWN_INST_ID}" deploy/challenge -- sh -c 'id; touch /root_write_test 2>&1 || true; touch /tmp/ok_test && echo "/tmp write OK"; ls /var/run/secrets/kubernetes.io/serviceaccount 2>&1 || true'
```

- **合格**:
  - `id` が `uid=1000(ctf) gid=1000(ctf)`
  - `/root_write_test` が `Read-only file system` で失敗
  - `/tmp/ok_test` は書き込み成功
  - `serviceaccount` が `No such file or directory`

### Test 6: `ValidatingAdmissionPolicy` ガードレール（特権 Pod 拒否）

テスト用の `ValidatingAdmissionPolicy` を適用し、`inst-vap-test` へ `privileged: true` Pod の作成を試みます。

```bash
kubectl apply -f - <<'EOF'
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata:
  name: deny-privileged-challenge-pods
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
      - apiGroups: [""]
        apiVersions: ["v1"]
        operations: ["CREATE", "UPDATE"]
        resources: ["pods"]
  validations:
    - expression: "object.spec.containers.all(c, !has(c.securityContext) || !has(c.securityContext.privileged) || c.securityContext.privileged == false)"
      message: "privileged containers are forbidden in challenge namespaces"
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata:
  name: deny-privileged-challenge-pods-binding
spec:
  policyName: deny-privileged-challenge-pods
  validationActions: ["Deny"]
  matchResources:
    namespaceSelector:
      matchExpressions:
        - key: kubernetes.io/metadata.name
          operator: In
          values: ["inst-vap-test"]
EOF

kubectl create namespace inst-vap-test
kubectl -n inst-vap-test run priv-escape --image=alpine:3.20 --overrides='{"spec":{"containers":[{"name":"priv-escape","image":"alpine:3.20","command":["sleep","60"],"securityContext":{"privileged":true}}]}}'
kubectl delete namespace inst-vap-test
```

- **合格**: `Error from server (Forbidden): ... privileged containers are forbidden in challenge namespaces` で API Server が作成を拒否する。

---

## Appendix: Kustomize (`k8s/apps/overlays/dev-k3d`) で `api` / `web` もクラスタ内起動する手順

Step 2 では Go API をホスト側で直接起動しましたが、ArgoCD 移行を見据えた 2 層 IaC 構成（`k8s/apps/overlays/dev-k3d`）を使うと、`postgres` / `redis` に加えて **`challenge-api` と `web` もクラスタ内でまとめて稼働** させ、ローカル Traefik `IngressRoute` 経由で検証できます。

> - Step 2.1 の旧 `k8s/system/` マニフェスト（`ctfbasis-env` Secret）とは構成が異なるため、新規作成した `k3d` クラスタ（Step 1 直後、または `scripts/dev-cluster.sh` 実行後）で試すことを推奨します。
> - ローカルアクセス用の Traefik `IngressRoute`（`portal.127.0.0.1.nip.io` / `api.127.0.0.1.nip.io`、`entryPoints: [web]`）は **`k8s/apps/overlays/dev-k3d/ingressroutes.yaml` のみに完全隔離** されており、`k8s/apps/base/` および `k8s/apps/overlays/prod-proxmox/` には一切混入しません。

### A.1 `challenge-api` / `web` イメージをビルドして `k3d-ctfbasis-reg:5000` へ Push

ホスト側から `k3d-ctfbasis-reg` を名前解決できるようにしたうえで（Step 2.2 で `/etc/hosts` に `127.0.0.1 k3d-ctfbasis-reg` を未追加の場合のみ先頭 1 行を実行）、両イメージをビルド＆Push します。

```bash
# 未設定の場合のみ /etc/hosts にレジストリ名を追記
grep -q "k3d-ctfbasis-reg" /etc/hosts || echo "127.0.0.1 k3d-ctfbasis-reg" | sudo tee -a /etc/hosts

# API イメージのビルド & Push
docker build -t k3d-ctfbasis-reg:5000/ctfbasis/api:dev api && docker push k3d-ctfbasis-reg:5000/ctfbasis/api:dev

# Web イメージのビルド & Push（ローカル IngressRoute の API URL をビルド時注入）
docker build --build-arg NEXT_PUBLIC_API_BASE_URL=http://api.127.0.0.1.nip.io:8080 -t k3d-ctfbasis-reg:5000/ctfbasis/web:dev web && docker push k3d-ctfbasis-reg:5000/ctfbasis/web:dev
```

### A.2 統一 Secret (`ctfbasis-secrets`) の作成

`k8s/apps/` は実シークレットを Git に含めず、`ctf-system` 内の単一 Secret `ctfbasis-secrets`（全 8 キー）を `secretKeyRef` で参照します。ローカル専用のダミー値で作成します（空文字の 3 キーは `dev-k3d` では任意）。

```bash
kubectl create namespace ctf-system --dry-run=client -o yaml | kubectl apply -f -
kubectl create secret generic ctfbasis-secrets -n ctf-system --from-literal=POSTGRES_DB=ctfbasis --from-literal=POSTGRES_USER=ctfbasis --from-literal=POSTGRES_PASSWORD=localdev_postgres_pass --from-literal=JWT_SECRET=localdev_jwt_secret_change_me --from-literal=INTERNAL_API_TOKEN=localdev_master_secret_change_me --from-literal=REGISTRY_PUSH_USERNAME= --from-literal=REGISTRY_PUSH_PASSWORD= --from-literal=CTFD_SSO_SECRET= --dry-run=client -o yaml | kubectl apply -f -
```

### A.3 Kustomize (`dev-k3d`) のデプロイ

```bash
kubectl apply -k k8s/apps/overlays/dev-k3d
kubectl get pods,svc,ingressroute -n ctf-system -o wide
```

> `postgres` / `redis` / `challenge-api` / `web` の全 Pod が `Running` かつ `NODE` 列が `k3d-ctfbasis-dev-agent-0`（`ctf.io/pool=system`）に配置されていることを確認します。

### A.4 DB マイグレーション実行とローカル `IngressRoute` 疎通確認

`postgres` へポートフォワードして `goose` マイグレーションを適用し、ローカル Traefik `IngressRoute` 経由で API と Web ポータルの応答を確認します。

```bash
# DB マイグレーション（ポートフォワードをバックグラウンド起動して goose 実行）
kubectl port-forward -n ctf-system svc/postgres 5432:5432 &
go run github.com/pressly/goose/v3/cmd/goose@latest -dir api/db/migrations postgres "postgres://ctfbasis:localdev_postgres_pass@127.0.0.1:5432/ctfbasis?sslmode=disable" up

# クラスタ内 API / Web のローカル IngressRoute 確認
curl -i http://api.127.0.0.1.nip.io:8080/health
curl -I http://portal.127.0.0.1.nip.io:8080
```

- **合格**: `http://api.127.0.0.1.nip.io:8080/health` が `200 OK`、`http://portal.127.0.0.1.nip.io:8080` が `200 OK`（または Next.js の正常リダイレクト）を返す。

### A.5 プラットフォームポリシー (`k8s/platform/policies`) のローカル適用メモ

本番用のセキュリティポリシー群（3 つの `ValidatingAdmissionPolicy`・`RuntimeClass`・`CiliumClusterwideNetworkPolicy`）は `k8s/platform/policies/` にまとまっています。

- **Cilium 導入済みクラスタ**: Kustomize で一括適用できます。
  ```bash
  kubectl apply -k k8s/platform/policies
  ```
- **標準 CNI の `k3d`（Cilium CRD なし）**: `CiliumClusterwideNetworkPolicy` の適用でエラーになるため、`ValidatingAdmissionPolicy`（`restrict-challenge-api-scope` / `deny-privileged-challenge-pods` / `require-system-pool-selector`）のみを直接適用して検証します。
  ```bash
  kubectl apply -f k8s/platform/policies/validating-admission-policy.yaml
  kubectl get validatingadmissionpolicy,validatingadmissionpolicybinding
  ```

---

## Step 4: 停止・再開・完全削除（後片付け）

作業を終えるときはクラスタを止めるだけでメモリを即座に解放できます。

```bash
# 一時停止（設定や DB データは保持・メモリ解放）
k3d cluster stop ctfbasis-dev

# 再開
k3d cluster start ctfbasis-dev

# 完全削除（検証完了後にクリーンアップ）
k3d cluster delete ctfbasis-dev
rm -f /tmp/k3d-ctfbasis.yaml /tmp/pwn-test.tar /tmp/ssh-test.tar /tmp/web-test.tar
```
