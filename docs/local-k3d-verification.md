# ローカル `k3d` クラスタ境界検証手順書（プラン ②-A・標準 CNI）

＝＝＝＝＝＝＝注意！！コマンドはバックスラッシュを除いた１行のものを実行すること。mdに貼ってあるコマンドをそのままはるとめんどくさいときがある。＝＝＝＝＝＝＝＝＝＝＝＝＝

ローカル Linux マシン上の Docker だけで、CTFbasis の **擬似 3層クラスタ隔離・NetworkPolicy 遮断・脱 `docker.sock`・Pod ハードニング・Admission ガードレール** を段階的に検証するための手順書です。

- **対象構成**: プラン ②-A（k3s 標準 CNI / 監視なし / 目安 RAM: 2.5〜3.5 GB）
- **ポート範囲**: Web `8080`/`8443`、Pwn `30000-30009`（10個）、SSH `32000-32009`（10個）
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

### 1.1 クラスタ作成

```bash
k3d cluster create ctfbasis-dev \
  --servers 1 \
  --agents 2 \
  --registry-create k3d-ctfbasis-reg:0.0.0.0:5000 \
  --port "8080:80@loadbalancer" \
  --port "8443:443@loadbalancer" \
  --port "30000-30009:30000-30009@agent:1" \
  --port "32000-32009:32000-32009@agent:1" \
  --k3s-node-label "ctf.io/pool=system@agent:0" \
  --k3s-node-label "ctf.io/pool=challenge@agent:1" \
  --k3s-arg "--node-taint=node-role.kubernetes.io/control-plane=true:NoSchedule@server:0" \
  --k3s-arg "--node-taint=ctf.io/pool=challenge:NoSchedule@agent:1"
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
# Namespace 作成
kubectl apply -f k8s/system/namespace.yaml
kubectl apply -f k8s/shared/namespace.yaml

# Postgres 用 Secret 作成（ローカル検証用の一時パスワード）
kubectl create secret generic ctfbasis-env -n ctf-system \
  --from-literal=db=ctfbasis \
  --from-literal=user=ctfbasis \
  --from-literal=password=localdev_postgres_pass

# Postgres / Redis / Registry / NetworkPolicy を投入
kubectl apply -f k8s/system/
kubectl apply -f k8s/shared/

# 起動と NetworkPolicy 適用を確認
kubectl get pods,svc,networkpolicy -n ctf-system -o wide
```

> `postgres` / `redis` / `registry` がすべて `Running` かつ `NODE` 列が `k3d-ctfbasis-dev-agent-0` であることを確認します。

### 2.2 ローカル検証用 `.env` と DB マイグレーション・API 起動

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
   ```
4. `goose` で DB マイグレーション（`00001`〜`00003` の `+goose Up` のみ）を適用し、API を起動する：
   ```bash
   go run github.com/pressly/goose/v3/cmd/goose@latest \
     -dir api/db/migrations postgres \
     "postgres://ctfbasis:localdev_postgres_pass@127.0.0.1:5432/ctfbasis?sslmode=disable" up

   cd api && go run ./cmd/server
   ```

---

## Step 3: 6 つのセキュリティ境界テスト（プラン ②-A）

### Test 1: 3 層ノード隔離（問題 Pod が `agent-1` のみに載るか）

API 経由で `pwn` / `ssh` / `web_private` の問題インスタンスを起動後、配置先を確認します。

```bash
kubectl get pods -A -o wide | grep -E "inst-|ctf-shared"
kubectl get svc -A | grep NodePort
```

- **合格**: すべての問題 Pod の `NODE` 列が `k3d-ctfbasis-dev-agent-1` であり、`agent-0` / `server-0` には 1 つも配置されない。`NodePort` が `30000-30009` または `32000-32009` の範囲に収まり、`externalTrafficPolicy: Local` になっている（`kubectl get svc -n inst-<id> challenge -o jsonpath='{.spec.externalTrafficPolicy}'` → `Local`）。

### Test 2: 脱 `docker.sock` & `@sha256:` Digest 固定 Push

テスト用イメージを tar 化し、`docker.sock` を使わない API (`POST /api/challenges/:id/artifact`) へアップロードします。

```bash
# 例: pwn-base をビルドして docker save
docker build -t ctf-pwn-test:v1 challenge-base-images/pwn-base
docker save ctf-pwn-test:v1 -o /tmp/pwn-test.tar

# author/admin の JWT でアップロード
curl -sS -X POST "http://127.0.0.1:8080/api/challenges/<CHALL_ID>/artifact" \
  -H "Authorization: Bearer <AUTHOR_JWT>" \
  -F "internal_port=9999" \
  -F "file=@/tmp/pwn-test.tar"
```

- **合格**: レスポンス JSON の `image` フィールドが `.../challenges/<CHALL_ID>@sha256:<64文字hex>` になっている。また `player` ロールの JWT で叩くと `403 Forbidden` になる。

### Test 3: 問題コンテナ内からの横展開遮断（NetworkPolicy）

起動済みの **Pwn Pod** または **SSH Pod** の中に入り、基盤・他問題への接続を試みます。

```bash
# 問題コンテナ内に入る（docker exec -it と同じ）
kubectl exec -it -n inst-<INSTANCE_ID> deploy/challenge -- sh

# --- コンテナ内で実行 ---
# 1. PostgreSQL (:5432) へ接続試行 -> 遮断 (timeout)
timeout 3 sh -c 'cat < /dev/null > /dev/tcp/postgres.ctf-system.svc.cluster.local/5432' && echo "NG: REACHABLE" || echo "OK: BLOCKED"

# 2. Registry (:5000) へ接続試行 -> 遮断 (timeout)
timeout 3 sh -c 'cat < /dev/null > /dev/tcp/registry.ctf-system.svc.cluster.local/5000' && echo "NG: REACHABLE" || echo "OK: BLOCKED"

# 3. 別の inst-<別ID> Pod IP へ接続試行 -> 遮断 (timeout)
timeout 3 sh -c 'cat < /dev/null > /dev/tcp/<OTHER_POD_IP>/9999' && echo "NG: REACHABLE" || echo "OK: BLOCKED"
```

- **合格**: `postgres:5432`・`registry:5000`・他 `inst-*` Pod IP がすべて `OK: BLOCKED`（タイムアウト）になる。SSH Pod のみ `challenge-api.ctf-system.svc.cluster.local:8080` 向け Egress が許可されていることを `kubectl describe networkpolicy -n inst-<SSH_ID> challenge` で確認。

### Test 4: インスタンス固有 HMAC トークンの他インスタンス拒否

SSH Pod 内の環境変数 `INTERNAL_API_TOKEN`（インスタンス A 用）を使い、別インスタンス ID（B）の資格情報上書きを試みます。

```bash
TOKEN_A=$(kubectl exec -n inst-<ID_A> deploy/challenge -- printenv INTERNAL_API_TOKEN)

curl -i -X POST "http://127.0.0.1:8080/internal/instances/<ID_B>/credentials" \
  -H "Content-Type: application/json" \
  -H "X-Internal-Token: ${TOKEN_A}" \
  -d '{"username":"ctf","password":"hacked"}'
```

- **合格**: `HTTP/1.1 401 Unauthorized` が返る（マスターシークレット `INTERNAL_API_TOKEN` 生値でも同様に `401`）。

### Test 5: シェル奪取後の行動制限（Pod Hardening）

Pwn Pod 内で権限・書き込み・K8s トークン有無を確認します。

```bash
kubectl exec -n inst-<PWN_ID> deploy/challenge -- sh -c '
  id
  touch /root_write_test 2>&1 || true
  touch /tmp/ok_test && echo "/tmp write OK"
  ls /var/run/secrets/kubernetes.io/serviceaccount 2>&1 || true
'
```

- **合格**:
  - `id` が `uid=1000(ctf) gid=1000(ctf)`
  - `/root_write_test` が `Read-only file system` で失敗
  - `/tmp/ok_test` は書き込み成功
  - `serviceaccount` ディレクトリが `No such file or directory`

### Test 6: `ValidatingAdmissionPolicy` ガードレール（特権 Pod 拒否）

[secure-infra-blueprint.md](secure-infra-blueprint.md) §5.3 の `ValidatingAdmissionPolicy` / `ValidatingAdmissionPolicyBinding` を適用した後、`inst-vap-test` Namespace に `privileged: true` Pod の作成を試みます。

```bash
kubectl create namespace inst-vap-test
kubectl -n inst-vap-test run priv-escape --image=alpine:3.20 --overrides='{
  "spec": {
    "containers": [{
      "name": "priv-escape",
      "image": "alpine:3.20",
      "command": ["sleep", "60"],
      "securityContext": {"privileged": true}
    }]
  }
}'
kubectl delete namespace inst-vap-test
```

- **合格**: `Error from server (Forbidden): ... ValidatingAdmissionPolicy ...` で API Server が作成を拒否する。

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
rm -f /tmp/k3d-ctfbasis.yaml /tmp/pwn-test.tar
```
