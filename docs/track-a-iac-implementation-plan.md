# トラック A 実装計画書：クラスタ内デプロイ・IaC 実マニフェスト化・孤児 Namespace 掃除

- **作成日**: 2026-12-10
- **ステータス**: 計画レビュー待ち（承認後に実装着手）
- **関連ドキュメント**:
  - 全体実装計画: [secure-infra-implementation-plan.md](secure-infra-implementation-plan.md)
  - 詳細インフラ設計書: [secure-infra-blueprint.md](secure-infra-blueprint.md)
  - 残タスク・課題メモ: [remaining-tasks-2026-12-09.md](remaining-tasks-2026-12-09.md)
  - ローカル検証手順書: [local-k3d-verification.md](local-k3d-verification.md)

---

## 1. スコープと確定した設計判断

本フェーズ（トラック A）では、設計書に定義された **ArgoCD 移行前提の 2 層 IaC 構成（`k8s/apps/` + `k8s/platform/`）** を実マニフェスト化し、あわせて **消去法スケジューリングの廃止**・**`dev-cluster.sh` 更新**・**孤児 `inst-*` Namespace Reconciler（C-6 残り）** を実装する。

> ※ 監視・脅威検知スタック（`monitoring/`・`tetragon/`）は Phase 6（後回し）として今回のスコープから除外する。

### 確定した 5 つの設計判断

| # | 領域 | 確定方針 |
|---|---|---|
| **1** | **Secret 管理** | `dev-k3d` / `prod-proxmox` ともにマニフェスト側は **`secretKeyRef` 参照のみ** とし、実 Secret（ダミー値含む）は Git に置かず `kubectl create secret`（将来は SOPS / External Secrets）で外部投入する。Secret キー名は `POSTGRES_DB` / `POSTGRES_USER` / `POSTGRES_PASSWORD` 等に統一する（C-15 解消）。 |
| **2** | **`dev-k3d` クラスタ内稼働 & ローカル IngressRoute** | `dev-k3d` overlay に `challenge-api` / `web` の Deployment を含め、`k3d-ctfbasis-reg:5000/ctfbasis/{api,web}:dev` を参照する。ローカルアクセス用の Traefik `IngressRoute` は **`k8s/apps/overlays/dev-k3d/ingressroutes.yaml` のみに完全隔離** し、`base/` および `prod-proxmox/` には一切混ぜない。ビルド〜Push〜起動手順もドキュメント化する。 |
| **3** | **消去法スケジューリング廃止（§0）** | 本番 (`prod-proxmox`) は全 3 層に `NoSchedule` Taint を付与する。`coredns` は k3s 標準の Control-Plane Toleration に任せ、`local-path-provisioner` の helper Pod 用 Toleration のみ宣言マニフェスト化する。さらに **`ValidatingAdmissionPolicy` で `ctf-system` 内の全 Pod に `nodeSelector["ctf.io/pool"] == "system"` を必須強制** する（`dev-k3d` でも `nodeSelector` を付与するため両環境で一貫動作）。 |
| **4** | **孤児 `inst-*` Namespace Reconciler（C-6 残り）** | トラック A に含め、**二重ガード（① `ctf/type` ラベル必須 ＋ ② `CreationTimestamp` が 5 分以上経過 ＋ ③ DB に未終了レコードなし）** で安全に削除する実装とユニットテストを追加する。手動作成の `inst-vap-test` 等や起動中インスタンスは絶対に誤削除しない。 |
| **5** | **既存 `k8s/` ディレクトリの扱い** | 既存の `k8s/system/`・`k8s/shared/`・`k8s/traefik/` は後方互換のため今回は残し、`k8s/apps/` 移行確認後に別タイミングで整理・削除する。 |

---

## 2. ターゲットディレクトリ構成と変更対象ファイル一覧

### 2.1 新規作成ファイル (`[NEW]`)

#### (A) `k8s/apps/` — CTFbasis アプリ本体（Kustomize）
```text
k8s/apps/
├── base/
│   ├── kustomization.yaml          # 全 base リソースの集約
│   ├── namespaces.yaml             # ctf-system, ctf-shared (PSA ラベル付)
│   ├── rbac.yaml                   # challenge-api SA + 最小権限 ClusterRole / Binding
│   ├── postgres.yaml               # PostgreSQL 16 + PVC + ClusterIP (POSTGRES_* Secret キー統一)
│   ├── redis.yaml                  # Redis 7 + PVC + ClusterIP
│   ├── networkpolicy.yaml          # ctf-system / ctf-shared 隔離 NetworkPolicy
│   ├── challenge-api.yaml          # Go API Deployment (IN_CLUSTER=true, 非root, ConfigMap + secretKeyRef) + Service (:8080)
│   └── web.yaml                    # Next.js Deployment (USER nextjs, port 3000) + Service (:3000)
└── overlays/
    ├── dev-k3d/
    │   ├── kustomization.yaml      # images 差し替え (k3d-ctfbasis-reg:5000/ctfbasis/{api,web}:dev) + patch + ローカル IngressRoute
    │   ├── patch-dev.yaml          # nodeSelector: {ctf.io/pool: system} (Taintなし許容), DEFAULT_RUNTIME_CLASS=none, REGISTRY_INSECURE=true, ポート 30000-30009/32000-32009
    │   └── ingressroutes.yaml      # ローカル専用 (portal.127.0.0.1.nip.io / api.127.0.0.1.nip.io, entryPoints: [web]) ※dev-k3d のみ
    └── prod-proxmox/
        ├── kustomization.yaml      # 本番設定・system 配置固定・cloudflared・本番 IngressRoute
        ├── patch-system-placement.yaml # 全 ctf-system Deployment へ nodeSelector + ctf.io/pool=system:NoSchedule Toleration 付与
        ├── patch-prod-env.yaml     # DEFAULT_RUNTIME_CLASS=gvisor, CHALLENGE_NODE_POOL=challenge, ALLOW_SELF_REGISTER=false, REGISTRY_INSECURE=false, Zot 内部 CA マウント
        ├── cloudflared.yaml        # Cloudflare Tunnel Deployment (System Worker 固定, secretKeyRef)
        └── ingressroutes.yaml      # 本番用 IngressRoute (portal / api 用)
```

#### (B) `k8s/platform/` — クラスタ基盤アドオン & セキュリティポリシー（Helmfile + Kustomize）
```text
k8s/platform/
├── helmfile.yaml                       # Cilium / cert-manager / Traefik / Zot のバージョン・順序・values 定義
├── cilium/
│   └── values.yaml                     # eBPF kube-proxy 置換 + Hubble (ctf.io/pool=system 配置)
├── cert-manager/
│   ├── values.yaml                     # cert-manager (ctf.io/pool=system 配置)
│   └── internal-ca.yaml                # 内部 Root CA ClusterIssuer + Zot 証明書 (Certificate)
├── traefik/
│   └── values.yaml                     # Traefik v3 (System Worker 固定, 30000/32000 ポートなし)
├── zot/
│   ├── values.yaml                     # Zot OCI Registry (TLS + api-pusher/node-puller RBAC, System Worker 固定)
│   └── zot-proxy-config.yaml           # /v2/_catalog・/tags/list 遮断サイドカープロキシ設定 (ConfigMap)
├── policies/
│   ├── kustomization.yaml              # ポリシー群の Kustomize エントリ
│   ├── runtimeclass.yaml               # gvisor / runc / kata RuntimeClass
│   ├── ccnp-challenge-isolation.yaml   # CiliumClusterwideNetworkPolicy (RFC1918 / LAN / メタデータ遮断)
│   └── validating-admission-policy.yaml # ValidatingAdmissionPolicy + Binding (SA 操作先限定 / 特権 Pod 禁止 / ctf-system nodeSelector 必須)
└── kube-system/
    └── local-path-config.yaml          # local-path-provisioner helper Pod 用 Toleration 宣言設定 (§0 対応)
```

### 2.2 変更ファイル (`[MODIFY]`)

| ファイルパス | 変更内容 |
|---|---|
| [scripts/dev-cluster.sh](../scripts/dev-cluster.sh) | 擬似 3 層（`server:0` / `agent:0` System / `agent:1` Challenge Taint）＋ `k3d-ctfbasis-reg:5000` ローカル Registry ＋ ポート絞り込み（`8080`/`8443`、`30000-30009@agent:1`、`32000-32009@agent:1`）へ更新 |
| [docs/local-k3d-verification.md](local-k3d-verification.md) | `dev-k3d` overlay を使った `api` / `web` の `docker build` → `k3d-ctfbasis-reg:5000` Push → `kubectl create secret` → `kubectl apply -k k8s/apps/overlays/dev-k3d` → ローカル `IngressRoute` 確認までの 1 行コマンド手順を追記 |
| [api/internal/runtime/driver.go](../api/internal/runtime/driver.go) | 孤児 Namespace 掃除用のオプショナルインタフェース `OrphanNamespaceCleaner`（`ListManagedInstanceNamespaces` / `DeleteNamespace` 相当、または `CleanupOrphanNamespaces`）を定義（既存 `RuntimeDriver` の破壊的変更なし） |
| [api/internal/runtime/k8s/driver.go](../api/internal/runtime/k8s/driver.go) | `ctf/type` ラベル付きかつ `inst-` プレフィックスの Namespace を一覧取得し、指定の猶予時間超過かつアクティブ集合に含まれない孤児 Namespace のみ削除するメソッドを実装 |
| [api/internal/runtime/k8s/driver_test.go](../api/internal/runtime/k8s/driver_test.go) | 孤児 Namespace 掃除のユニットテスト追加（① 5 分超・ラベルあり・DB なし → 削除、② 作成 2 分未満 → 保護、③ `ctf/type` ラベルなし `inst-vap-test` → 保護、④ DB にアクティブ行あり → 保護、⑤ 既に `DeletionTimestamp` あり → スキップ） |
| [api/internal/service/instance.go](../api/internal/service/instance.go) | `CleanupOrphanNamespaces(ctx, gracePeriod)` を実装（DB の `ListAllInstances` / 未終了インスタンス集合と照合して孤児 Namespace を安全に削除） |
| [api/internal/worker/cleanup.go](../api/internal/worker/cleanup.go) | `runOnce` で `DestroyExpiredInstances` に続けて `CleanupOrphanNamespaces`（猶予時間 5 分）を呼び出すよう拡張 |

---

## 3. 詳細仕様

### 3.1 統一 Secret 契約（`ctfbasis-secrets` in `ctf-system`）
`k8s/apps/base/` の全コンポーネントは以下の単一 Secret（または用途別キー）を `secretKeyRef` で参照する（実値は Git へ含めない）：

| キー名 | 参照元 | 用途 |
|---|---|---|
| `POSTGRES_DB` | `postgres`, `challenge-api` | DB 名 |
| `POSTGRES_USER` | `postgres`, `challenge-api` | DB ユーザー |
| `POSTGRES_PASSWORD` | `postgres`, `challenge-api` | DB パスワード |
| `JWT_SECRET` | `challenge-api` | JWT 署名シークレット |
| `INTERNAL_API_TOKEN` | `challenge-api` | インスタンス別 HMAC 派生マスターシークレット |
| `REGISTRY_PUSH_USERNAME` | `challenge-api` | Zot Push 用ユーザー（`dev-k3d` では空文字可） |
| `REGISTRY_PUSH_PASSWORD` | `challenge-api` | Zot Push 用パスワード（`dev-k3d` では空文字可） |
| `CTFD_SSO_SECRET` | `challenge-api` | CTFd SSO 共有シークレット（未連携時は空文字可） |

※ 本番の Cloudflare Tunnel 用トークンは別 Secret `cloudflared-token` (`TUNNEL_TOKEN`) として分離する。

### 3.2 `dev-k3d` ビルド〜Push〜起動フロー（`IngressRoute` の隔離）
- **API イメージ**: `docker build -t k3d-ctfbasis-reg:5000/ctfbasis/api:dev api && docker push k3d-ctfbasis-reg:5000/ctfbasis/api:dev`
- **Web イメージ**: `docker build --build-arg NEXT_PUBLIC_API_BASE_URL=http://api.127.0.0.1.nip.io:8080 -t k3d-ctfbasis-reg:5000/ctfbasis/web:dev web && docker push k3d-ctfbasis-reg:5000/ctfbasis/web:dev`
- **ローカル専用 `IngressRoute`**（`k8s/apps/overlays/dev-k3d/ingressroutes.yaml` のみに配置）:
  - `Host(\`portal.127.0.0.1.nip.io\`)` → `web:3000` (`entryPoints: ["web"]`)
  - `Host(\`api.127.0.0.1.nip.io\`)` → `challenge-api:8080` (`entryPoints: ["web"]`)
  - `base/` および `prod-proxmox/` にはローカルホスト名や HTTP (`web`) エントリポイントを一切混入させない。

### 3.3 `ValidatingAdmissionPolicy` ガードレール（3 ポリシー）
`k8s/platform/policies/validating-admission-policy.yaml` に以下の 3 ポリシーを定義する：
1. **`restrict-challenge-api-scope`**: `system:serviceaccount:ctf-system:challenge-api` による Namespace / Deployment / Service / NetworkPolicy 操作先を `ctf-shared` および `inst-*` に限定。
2. **`deny-privileged-challenge-pods`**: `ctf-shared` / `inst-*` 内の Pod で `privileged: true`、`hostNetwork`、`hostPID`、`hostIPC`、`hostPath`、および `automountServiceAccountToken != false` を拒否。
3. **`require-system-pool-selector`**: `ctf-system` 内の全 Pod に `spec.nodeSelector['ctf.io/pool'] == 'system'` を必須化し、消去法スケジューリングによる他ノード流出を API Server レベルで防止。

### 3.4 孤児 `inst-*` Namespace Reconciler の安全条件
`CleanupOrphanNamespaces(ctx, 5*time.Minute)` は以下を **すべて満たす** Namespace のみを削除対象とする：
1. Namespace 名が `inst-` で始まる（`<instanceID>` が UUID 形式）
2. ラベル `ctf/type` が存在する（API が生成した管理対象 Namespace であり、`inst-vap-test` 等の手動 Namespace は対象外）
3. `DeletionTimestamp == nil`（既に削除進行中でない）
4. `time.Since(ns.CreationTimestamp.Time) >= gracePeriod`（既定 5 分。起動処理中の競合を防止）
5. DB の `instances` テーブルに当該 `instanceID` の未終了レコード（`phase != 'terminated'`）が存在しない

---

## 4. 影響範囲
- 既存の `k8s/system/`・`k8s/shared/`・`k8s/traefik/`・`scripts/init-manifests.sh` は変更しないため後方互換を完全に維持する。
- Go バックエンドの変更はオプショナルインタフェース追加＋Cleanup Worker 拡張のみであり、既存 API エンドポイント・DB スキーマ・フロントエンドへの破壊的変更は発生しない。
- `.env` や実認証情報ファイルは一切作成・コミットしない。

---

## 5. 検証・確認方法

実装完了後、以下をすべて実行して合格を確認する（コミット・push は行わない）：

1. **Kustomize ビルド検証**:
   - `kubectl kustomize k8s/apps/overlays/dev-k3d` → エラーゼロ、ローカル `IngressRoute` が含まれ、全 `ctf-system` Deployment に `nodeSelector: {ctf.io/pool: system}` が展開されること
   - `kubectl kustomize k8s/apps/overlays/prod-proxmox` → エラーゼロ、全 `ctf-system` Deployment に `nodeSelector` + `tolerations` (`ctf.io/pool=system:NoSchedule`) が展開され、ローカル `127.0.0.1.nip.io` が一切含まれないこと
   - `kubectl kustomize k8s/platform/policies` → エラーゼロで 3 つの VAP・CCNP・RuntimeClass が展開されること
2. **YAML 構文検証**:
   - `k8s/platform/`・`k8s/apps/` 配下の全 YAML ファイルを `python3 -c 'yaml.safe_load_all(...)'` で検証
3. **Go ビルド・テスト検証**:
   - `cd api && go build ./... && go vet ./... && go test -count=1 -v -race ./...` が 100% PASS（孤児 Namespace Reconciler の 5 ケース含む）
4. **シェルスクリプト構文検証**:
   - `bash -n scripts/dev-cluster.sh` がエラーゼロであること
