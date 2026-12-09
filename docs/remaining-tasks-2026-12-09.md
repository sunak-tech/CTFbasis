# CTFbasis 残タスク一覧 & 設計課題メモ

- **作成日**: 2026-12-09
- **前提**: Step 0〜3 のバックエンド堅牢化・ユニットテスト・[secure-infra-blueprint.md](secure-infra-blueprint.md)・[local-k3d-verification.md](local-k3d-verification.md) まで完了済み（未コミット）。
- **関連ドキュメント**:
  - [secure-infra-implementation-plan.md](secure-infra-implementation-plan.md)
  - [secure-infra-blueprint.md](secure-infra-blueprint.md)
  - [local-k3d-verification.md](local-k3d-verification.md)

---

## 0. 新規追加課題：基盤ノードの「消去法スケジューリング」問題と対策

### なぜ問題か
現在のローカル `k3d` 構成および既存マニフェスト（`k8s/system/postgres.yaml`, `redis.yaml`, `registry.yaml` 等）では、`agent-0`（System ノード）に `NoSchedule` Taint を付けず、基盤 Pod 側にも `nodeSelector` / `tolerations` を指定していない。その結果、**「`server-0` と `agent-1` が Taint で弾くから、消去法で `agent-0` に落ちる」** 状態になっている。

このままノードを増設した場合、以下のリスクが生じる：
1. **意図しないノードへの流出**: 新規ノード（検証用ノードや Taint 付与前の新規 Challenge Worker 等）を追加した瞬間、DB・Registry・API や一般 Pod がそちらへスケジューリングされ、セキュリティ境界が崩れる。
2. **Stateful Pod（`local-path` PVC）の再起動トラブル**: `postgres` や `zot` が意図しないノードに初回配置されると、ローカルディスク（`local-path`）がそのノードに固定されてしまい、後から移設しづらくなる。

### `coredns` など k3s 自動生成 Pod はどう扱うか
3 層すべてのノード（Control-Plane / System / Challenge）に `NoSchedule` Taint を付けると、k3s が自動生成する `kube-system` Pod が `Pending` になる懸念がある。対策は以下の通り整理する：

- **`coredns` / `metrics-server`（k3s 標準アドオン）**:
  - k3s 標準マニフェストの `coredns` は `node-role.kubernetes.io/control-plane:NoSchedule` に対する Toleration を標準で持つため、Control-Plane ノードに配置可能（軽量で数十 MB）。
  - System ノード側へ寄せたい場合も手動 `kubectl edit` は避け、`k3s server --disable=coredns` ＋ Helm/Kustomize 管理、または `HelmChartConfig` 相当の宣言的設定で `nodeSelector` + `tolerations` を固定する。
- **`local-path-provisioner`**:
  - Pod 自体および PV 作成用 helper Pod に `ctf.io/pool=system` の Toleration を付与する（`local-path-config` ConfigMap で helper Pod テンプレートを制御可能）。
- **環境ごとの使い分け**:
  - **ローカル `dev-k3d`**: 単一マシン検証の簡便性を優先し、`agent-0` は Taint なし運用を許容。
  - **本番 `prod-proxmox`**: **全 3 層に `NoSchedule` Taint を付与（Fail-Closed）**し、すべての基盤・アプリ Pod（`ctf-system`, `traefik`, `cert-manager`, `zot`, `monitoring`）に Kustomize / Helm values で `nodeSelector: { ctf.io/pool: system }` + `tolerations` を明示指定する。

---

## 1. 直近の仕上げ・ローカル検証

- [ ] [local-k3d-verification.md](local-k3d-verification.md) に沿ったローカル `k3d` 実機検証（Step 1〜3: 6 つのセキュリティ境界テスト）
- [ ] [scripts/dev-cluster.sh](../scripts/dev-cluster.sh) の更新（ポート範囲 `30000-30009` / `32000-32009` 絞り込み・擬似 3 層化、必要時のみ）
- [ ] Step 0〜3 バックエンド堅牢化・テスト・設計書の最終レビューおよびコミット

---

## 2. クラスタ内デプロイ & IaC 実マニフェスト化

- [ ] **`challenge-api` / `web` のクラスタ内マニフェスト & 最小権限 RBAC 作成**: Deployment・Service・IngressRoute、ServiceAccount・ClusterRole の整備
- [ ] **全基盤・アプリ Pod への明示的 `nodeSelector` / `tolerations` 付与（§0 対応）**:
  - `postgres` / `redis` / `zot` / `challenge-api` / `web` / `traefik` / `cert-manager` に `ctf.io/pool=system` の `nodeSelector` + `NoSchedule` Toleration を宣言的に付与（消去法スケジューリングの廃止）
  - 本番 `prod-proxmox` での `coredns` / `local-path-provisioner` 配置方針（Control-Plane 配置 or Helm 宣言管理）の確定とマニフェスト化
  - （任意）`ValidatingAdmissionPolicy` に `ctf-system` / `inst-*` への `nodeSelector` 必須ルールを追加し、設定漏れによる誤配置を API Server レベルで防止
- [ ] **Secret キー名不整合の統一（C-15）**: [postgres.yaml](../k8s/system/postgres.yaml) のキー（`db`/`user`/`password`）と Go 側環境変数（`POSTGRES_DB`/`POSTGRES_USER`/`POSTGRES_PASSWORD`）の統一
- [ ] **セキュリティポリシーの実 YAML 化（C-12）**: `ValidatingAdmissionPolicy` / `CiliumClusterwideNetworkPolicy` / `RuntimeClass` (`gvisor`/`runc`/`kata`) を `k8s/platform/policies/` へ実ファイル化
- [ ] **ArgoCD 移行前提の IaC 構造化（[secure-infra-implementation-plan.md](secure-infra-implementation-plan.md) §1.3）**:
  - `k8s/platform/`: `helmfile.yaml`、Cilium / cert-manager / Traefik / Zot の `values.yaml`
  - `k8s/apps/`: Kustomize `base/` および `overlays/dev-k3d/`・`overlays/prod-proxmox/`
- [ ] **孤児 `inst-*` Namespace の Reconciler 実装（C-6 の残り）**: DB レコード消失後に k8s 側だけ残った孤児 `inst-*` Namespace を Cleanup Worker で定期削除

---

## 3. Step 4: 運用性・耐 DoS・フロントエンド強化

- [ ] **レート制限 & クラスタ総数上限（C-10）**: `/api/auth/*`・`POST /api/challenges/:id/instances` のレート制限、および `MAX_TOTAL_INSTANCES` 上限チェック
- [ ] **Admin 管理画面 UI (`/admin`)**: `web/src/app/(protected)/admin/` の実装（稼働インスタンス監視・強制破棄、ユーザーロール変更、手動クリーンアップ、統計表示）
- [ ] **作問者 UI の `runtime_class` 選択対応（任意）**: `web/src/app/(protected)/author/challenges/` に `gvisor`/`runc`/`kata` 選択 UI を追加
- [ ] **CTFd SSO リプレイ防止 & プラグイン本体**: `nonce` 検証追加（Redis 等での消費管理）と別リポジトリ側の CTFd プラグイン実装
- [ ] **JSON レスポンス DTO 整備**: `sql.NullString` 等が `{String, Valid}` 形式で露出する箇所のクリーン化
- [ ] **CI 自動化（任意）**: `sqlc diff` / `go vet` / `go test -race` / `web` ビルドの自動チェック

---

## 4. 本番 Proxmox VE 構築 & 最終検証（Phase 1〜6）

- [ ] **Phase 1**: Proxmox 4 VM（CTFd / Tier 1 CP / Tier 2 System / Tier 3 Challenge）作成 ＋ Proxmox Firewall（VM 外側 NIC ホワイトリスト）適用
- [ ] **Phase 2**: 3 層 k3s クラスタ構築（全 3 層 `NoSchedule` Taint 適用）＋ Cilium（eBPF / kube-proxy 置換 / Hubble）導入
- [ ] **Phase 3**: `cert-manager` 内部 Root CA ＋ Zot OCI Registry（TLS・`api-pusher`/`node-puller` RBAC）＋ Worker `registries.yaml` 設定
- [ ] **Phase 4**: gVisor (`runsc`) 導入・`RuntimeClass` 実動検証 ＋ `ValidatingAdmissionPolicy` / `CiliumClusterwideNetworkPolicy` 適用
- [ ] **Phase 5**: CTFbasis 本番デプロイ ＋ Cloudflare Tunnel（運営系と `*.challs-xxx.com` ドメイン分離）＋ ルーター Port Forward（Challenge VM 限定）＋ 本番侵入テスト
- [ ] **Phase 6（後回し）**: Prometheus + Grafana + Loki + Alloy + Tetragon の監視・脅威検知導入
