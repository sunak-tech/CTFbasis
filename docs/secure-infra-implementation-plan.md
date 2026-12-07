# 3層 Proxmox セキュア基盤設計 & バックエンド堅牢化 実装計画書

- **作成日**: 2026-12-01
- **関連ドキュメント**:
  - 現状監査レポート: [history/status-and-security-audit.md](history/status-and-security-audit.md)
  - 視覚的ダッシュボード: [history/architecture-overview.html](history/architecture-overview.html)

---

## Part 1: 確定したセキュアインフラ全体設計（To-Be ブループリント）

オンプレミス Proxmox VE 環境の特性を最大限に活かし、**「万が一 Pwn 等で RCE → コンテナ脱出（さらにはゲストカーネル突破）まで起きても、運営基盤・他問題・部内 LAN を守り抜ける 5 段階の多層防御」** と **「実践的なクラウドネイティブ k8s 運用学習」** を両立する構成とする。

### 1.1 全体トポロジー図（Proxmox 3層 k3s クラスタ ＋ 多層境界）

```mermaid
flowchart TB
    subgraph Internet["インターネット / 部外・自宅参加者"]
        Player["参加者 (Browser / nc / ssh)"]
        Author["問題作成者 (Browser)"]
    end

    CF["Cloudflare Edge<br/>・運営系ドメイン (UI/API)<br/>・問題専用別ドメイン (*.challs-xxx.com)"]
    Router["部室/自宅ルーター<br/>Port Forward: TCP 30000-32767 のみ"]

    subgraph Proxmox["オンプレ Proxmox VE (Proxmox Firewall による VM 外側ホワイトリスト制御)"]
        CTFd["CTFd VM (別VM・コンテナ権限ゼロ)<br/>スコアボード / フラグ検証 / SSO発行"]

        subgraph K3S["k3s クラスタ (Cilium eBPF CNI / kube-proxy 置換)"]
            subgraph CP["Tier 1: Control-Plane 専任 VM (k3s server)"]
                APIServer["kube-apiserver / etcd<br/>・NodeRestriction 有効<br/>・ValidatingAdmissionPolicy 強制<br/>・Taint: control-plane:NoSchedule"]
            end

            subgraph SYS_VM["Tier 2: System Worker VM (pool=system, NoSchedule Taint)"]
                CFD["cloudflared + Traefik Ingress"]
                subgraph NS_SYS["Namespace: ctf-system"]
                    Web["web (Next.js)"]
                    API["challenge-api (Go)<br/>go-containerregistry (脱 docker.sock)"]
                    DB[("PostgreSQL :5432")]
                    Zot["Zot OCI Registry :5000 (TLS必須)<br/>・api-pusher: Push/Pull可<br/>・node-puller: Pull専用・一覧禁止"]
                    CM["cert-manager (内部 Root CA)"]
                end
                subgraph NS_MON["Namespace: monitoring"]
                    Obs["Prometheus + Grafana + Loki<br/>+ Hubble UI (通信可視化)"]
                end
            end

            subgraph CHALL_VM["Tier 3: Challenge Worker VM群 (pool=challenge, NoSchedule Taint)"]
                Kubelet["containerd + gVisor (runsc)<br/>・registries.yaml (内部CA + Pull専用認証)<br/>・--pod-max-pids=256"]
                Tet["Tetragon (eBPF 脱出・不審挙動検知)"]
                subgraph NS_CHALL["Namespace: ctf-shared / inst-&lt;id&gt; (CiliumClusterwideNetworkPolicy 隔離)"]
                    WebPod["web_shared / web_private Pod<br/>(RuntimeClass: gvisor)"]
                    PwnPod["pwn Pod (1 User = 1 gVisor Pod)<br/>(非root socat / RO rootfs / 全Cap Drop)"]
                    SSHPod["ssh / boot2root Pod<br/>(NodePort + インスタンス別HMACトークン)"]
                end
            end
        end
    end

    Player & Author -- "HTTPS" --> CF --> CFD
    CFD --> Web --> API
    CFD -- "Cilium Pod網経由プロキシ" --> WebPod
    Player -- "素の nc / ssh" --> Router -- "Challenge VM のみに転送\n(externalTrafficPolicy: Local)" --> PwnPod & SSHPod

    API -- "HTTPS Push (Digest固定)" --> Zot
    Kubelet -- "HTTPS Pull専用 (registries.yaml)" --> Zot
    API -- "client-go" --> APIServer
    SSHPod -- "資格情報通知 (:8080 のみ許可)" --> API
```

### 1.2 確定した設計判断（Decision Summary）

| 設計領域 | 採用方針 | 選定理由・防げる脅威 |
|---|---|---|
| **VM・ノード分割** | **3層 k3s クラスタ**（① Control-Plane 専任 VM ／ ② System Worker VM ／ ③ Challenge Worker VM群）＋ 別 VM の CTFd | Taint / Toleration と `NodeRestriction` により、問題実行ノードと運営システム・Control Plane を VM レベルで分離する |
| **ハイパーバイザ境界** | 同一サブネット（または専用ブリッジ）＋ **Proxmox Firewall（VM 外側 NIC のホワイトリスト制御）** | 万が一 Challenge Worker VM の root を奪われ VM 内 Cilium を無効化されても、Proxmox 管理画面 (`:8006`)・部内 LAN・Postgres (`:5432`)・CTFd への通信をハイパーバイザ側で遮断する |
| **サンドボックス層** | **gVisor (`runsc`)** を標準 `RuntimeClass` とし、DB/API で問題ごとに切替可能にする（将来の Kata Containers や `runc` にも対応） | コンテナのシステムコールをユーザー空間で捕捉し、ホスト Linux カーネル脆弱性によるコンテナ脱出を阻止する |
| **Pwn 実行モデル** | **1 プレイヤー ＝ 1 gVisor Pod** 方式を維持し、`pwn-base` を **非 root `socat` (`UID 1000`) + `readOnlyRootFilesystem` + 全 Capability Drop** に刷新 | 他プレイヤーへの干渉を完全に防ぎつつ、シェル奪取後の書込・権限昇格・フォークボムを封じる |
| **外部公開・ドメイン** | ・Web 問題は**専用別ドメイン** (`*.challs-xxx.com`) に分離し、`cloudflared` + `Traefik` は **System Worker VM** に配置<br>・`nc` / `ssh` はルーターのポート転送先を **Challenge Worker VM のみ** に限定 ＋ `externalTrafficPolicy: Local` | ・XSS 等による運営ポータルへの Cookie 干渉防止、Worker 侵害時の Cloudflare 鍵漏洩防止<br>・素の `nc` / `ssh` 操作感を維持しつつ Control Plane 非露出と接続元実 IP 保持を両立 |
| **クラスタ CNI** | **Cilium (eBPF + kube-proxy replacement + Hubble)** | `CiliumClusterwideNetworkPolicy` により、個別 Namespace の設定漏れがあっても問題 Pod から LAN・基盤への通信をクラスタ横断で遮断し、Hubble で可視化する |
| **イメージ登録 & Registry** | ・Web UI からの tar アップロードを **`go-containerregistry` による直接 Push（`docker.sock` 完全廃止 + Digest 固定）** に変更<br>・レジストリに **Zot + `cert-manager` 内部 CA（TLS 必須）** を採用し、`registries.yaml` を整備 | 素の `registry:2` Basic 認証では不可能な **Push 権限 (`api-pusher`) と Pull 専用権限 (`node-puller`、`_catalog` 一覧取得禁止) の分離** を軽量に実現し、Worker 脱出時の他問題イメージ改ざん・一覧抜き取りを防止する |
| **監視・脅威検知** | **Prometheus + Grafana + Loki + Hubble UI + Tetragon** を段階導入 | TTL 削除後の Pod ログを Loki に保全し、Tetragon (eBPF) でホスト上の不審プロセス起動や `runsc` 脱出試行を検知する |
| **構成管理 (IaC)** | **ArgoCD 移行前提の Kustomize + Helmfile** 構成 | 現在は CLI（`helmfile` / `kubectl apply -k`）で省メモリ運用しつつ、将来無改修で ArgoCD `Application` へ移行できる構造にする |

### 1.3 ArgoCD 移行前提のターゲットディレクトリ構成

```text
k8s/
├── platform/                     # クラスタ基盤アドオン（現: helmfile sync → 将来: ArgoCD Applications）
│   ├── helmfile.yaml
│   ├── cilium/values.yaml        # eBPF CNI, kube-proxy replacement, Hubble
│   ├── cert-manager/             # Chart values + 内部 Root CA ClusterIssuer
│   ├── traefik/values.yaml       # System Worker 固定配置
│   ├── zot/values.yaml           # TLS + Pull/Push RBAC 設定
│   ├── monitoring/values.yaml    # kube-prometheus-stack + Loki + Promtail/Alloy
│   ├── tetragon/values.yaml      # Challenge Worker 向け eBPF 脱出検知ポリシー
│   └── policies/                 # CiliumClusterwideNetworkPolicy, ValidatingAdmissionPolicy, RuntimeClass
└── apps/                         # CTFbasis アプリ本体（Kustomize: 現 kubectl apply -k → 将来 ArgoCD）
    ├── base/                     # api, web, postgres, RBAC
    └── overlays/
        ├── dev-k3d/              # ローカル開発用（1ノード k3d・Taint緩和・軽量設定）
        └── prod-proxmox/         # 本番 Proxmox 3層クラスタ用（NodeSelector/Toleration・本番リソース）
```

---

## Part 2: 今回実施するフェーズ（詳細設計書作成 ＋ Step 0〜3 バックエンド堅牢化）の実装計画

### 2.1 スコープ概要

1. **インフラ詳細設計書（`docs/secure-infra-blueprint.md`）の作成**:
   - Proxmox 3層 VM スペック表、Proxmox Firewall ルール表、Zot `config.json`（TLS + RBAC）& Worker `registries.yaml` 設定例、k3s containerd の gVisor (`runsc`) テンプレート、Cilium / ValidatingAdmissionPolicy / Tetragon 設定例、および Phase 1〜6 の段階構築手順書（Runbook）を文書化する。
2. **バックエンド・ベースイメージ・マニフェストのセキュア改修 & ユニットテスト追加**:
   - Challenge 作成・変更系 API のロール制限（`author` / `admin` 限定化）
   - 自己登録（`/api/auth/register`）の有効/無効フラグ追加
   - `github.com/docker/docker` 完全撤去 & `github.com/google/go-containerregistry` による TLS / Auth / `@sha256:<digest>` 固定 Push への移行（脱 `docker.sock`）
   - アップロードサイズ上限（`413 Request Entity Too Large`）の強制
   - k8s Driver の `RuntimeClass` 対応（既定 `gvisor`、問題ごと上書き可）、NodePool 配置（`nodeSelector` / `tolerations`）、タイプ別 `SecurityContext`、`AutomountServiceAccountToken: false`、`ephemeral-storage` 上限、`externalTrafficPolicy: Local`
   - SSH 用 NetworkPolicy の Egress 厳格化（`challenge-api:8080` のみ許可）＋ インスタンス固有 HMAC トークン化
   - `terminating` 状態で滞留したインスタンスの再試行クリーンアップ対応
   - 未実装だった `web_private`（個人専用 Web インスタンス）の実装
   - `pwn-base` ベースイメージの非 root `socat` 化
   - 全改修箇所に対するユニットテストの整備

---

### 2.2 変更対象ファイル一覧と影響範囲

#### 新規作成ファイル (`[NEW]`)
| ファイルパス | 役割 |
|---|---|
| `docs/secure-infra-blueprint.md` | Proxmox FW 表・Zot RBAC・gVisor/Cilium 設定・段階構築手順を網羅した詳細設計書 |
| `api/db/migrations/00003_security_hardening.sql` | `challenges.runtime_class` カラムおよび `instances.terminating_at` カラム追加マイグレーション |
| `api/internal/auth/internal_token.go` | `HMAC-SHA256(masterSecret, instanceID)` によるインスタンス固有トークン派生・定数時間検証 |
| `api/internal/auth/internal_token_test.go` | インスタンス固有トークン・定数時間比較のユニットテスト |
| `api/internal/service/registry_pusher.go` | `go-containerregistry` を用いた TLS / CA証明書 / Basic認証対応の OCI Pusher 実装 |
| `api/internal/service/registry_pusher_test.go` | インメモリ TLS OCI Registry を用いた tar Push・Digest 固定・認証検証のユニットテスト |
| `api/internal/runtime/k8s/driver_test.go` | `client-go` fake クライアントによる全5タイプ・SecurityContext・NetworkPolicy 検証テスト |
| `k8s/system/networkpolicy.yaml` | `ctf-system` 内の DB・Registry・Redis への他 Namespace からのアクセスを遮断する NetworkPolicy |

#### 変更ファイル (`[MODIFY]`)
| ファイルパス | 変更内容 |
|---|---|
| `api/db/queries/challenges.sql` | `CreateChallenge` / `UpdateChallengeMetadata` に `runtime_class` を追加 |
| `api/db/queries/instances.sql` | `UpdateInstancePhase` で `terminating_at` を記録、`ListExpiredInstances` に `terminating` 滞留（2分超過）の再取得条件を追加 |
| `api/db/sqlc/*` | `sqlc generate` による自動再生成（※手動編集は一切行わない） |
| `api/go.mod`, `api/go.sum`, `api/Dockerfile` | `github.com/docker/docker` 削除、`github.com/google/go-containerregistry` 追加、`Dockerfile` の古い `go-connections` ワークアラウンド削除 |
| `api/internal/config/config.go` | Registry TLS/Auth 設定、`DefaultRuntimeClass`、`ChallengeNodePool`、`AllowSelfRegister`、`MaxArtifactMB` 等の環境変数追加 |
| `api/internal/middleware/role.go` | 複数ロール許容ミドルウェア `RequireRoles(roles ...string)` 追加 |
| `api/internal/middleware/internal.go` | 定数時間比較化、および `:id` とインスタンス別 HMAC トークンを照合する `InstanceInternalToken` 追加 |
| `api/internal/router/router.go` | Challenge 変更系 API に `RequireRoles("author", "admin")` 適用、内部 API に `InstanceInternalToken` 適用 |
| `api/internal/router/router_test.go` | `player` による Challenge 変更拒否 (403)、自己登録 OFF 時拒否 (403)、他インスタンス用 HMAC トークン拒否 (401) のテスト追加 |
| `api/internal/handler/auth.go` | `AllowSelfRegister == false` の場合に `POST /api/auth/register` を `403 Forbidden` で拒否 |
| `api/internal/handler/challenges.go`, `helper.go` | `http.MaxBytesReader` によるアップロード上限超過時の `413` 返却、Challenge 入力値バリデーション追加 |
| `api/internal/service/challenge.go` | Docker Client 依存を除去し `ImagePusher` 経由で `@sha256:<digest>` を DB 保存、`RuntimeClass` 対応 |
| `api/internal/service/instance.go` | `SpawnRequest` へ `RuntimeClass` 受け渡し、SSH 用 `INTERNAL_API_TOKEN` にインスタンス別派生トークンを設定 |
| `api/internal/runtime/driver.go` | `TypeWebPerUser` を `TypeWebPrivate = "web_private"` に統一、`SpawnRequest` に `RuntimeClass` フィールド追加 |
| `api/internal/runtime/k8s/driver.go` | `spawnWebPrivate` 実装、gVisor `RuntimeClass`、NodePool 配置、タイプ別 `SecurityContext`、SSH Egress の `challenge-api:8080` 限定化、`externalTrafficPolicy: Local` |
| `challenge-base-images/pwn-base/Dockerfile`, `entrypoint.sh` | root `xinetd` を廃止し、`UID 1000:1000` 非 root `socat`（`max-children`・`timeout` 付き）へ刷新 |
| `k8s/traefik/traefik-custom.yaml`, `k8s/shared/networkpolicy.yaml` | NodePort と衝突する `30000`/`32000` エントリポイント削除、`ctf-shared` の DNS Egress に `TCP/53` 追加 |
| `.env.example`, `.docker.env.example` | 安全なプレースホルダへの整理と新規環境変数の追記 |

#### 削除ファイル (`[DELETE]`)
| ファイルパス | 削除理由 |
|---|---|
| `api/internal/runtime/docker/driver.go` | 脱 `docker.sock` 方針と相反する未使用の Docker Driver 雛形のため |
| `challenge-base-images/pwn-base/xinetd.conf` | `pwn-base` の非 root `socat` 化に伴い不要となるため |

#### 影響範囲と後方互換性
- **フロントエンド (`web/`)**: `runtime_class` はリクエスト上で省略可能（未指定時はサーバー既定値 `DEFAULT_RUNTIME_CLASS` = `"gvisor"` を使用）とするため、既存の Next.js フロントエンドへの破壊的変更は発生しない。
- **ローカル k3d 開発環境**: `.env` で `DEFAULT_RUNTIME_CLASS=none`（または空）、`CHALLENGE_NODE_POOL=`（空）、`REGISTRY_INSECURE=true` と設定することで、gVisor 未導入の 1 ノード k3d 環境でもそのまま動作確認が可能。

---

### 2.3 コンポーネント別の詳細改修仕様

#### (1) DB マイグレーション (`00003_security_hardening.sql`)
```sql
-- +goose Up
ALTER TABLE challenges
    ADD COLUMN runtime_class TEXT NOT NULL DEFAULT ''
        CHECK (runtime_class IN ('', 'gvisor', 'runc', 'kata'));

ALTER TABLE instances
    ADD COLUMN terminating_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE instances DROP COLUMN terminating_at;
ALTER TABLE challenges DROP COLUMN runtime_class;
```
- `ListExpiredInstances` クエリを以下のように拡張し、`driver.Destroy` の一時的失敗で `terminating` のまま取り残されたレコードも 2 分経過後に Cleanup Worker が自動再試行できるようにする：
```sql
SELECT * FROM instances
WHERE (expires_at < NOW() AND phase NOT IN ('terminating', 'terminated'))
   OR (phase = 'terminating' AND terminating_at < NOW() - INTERVAL '2 minutes');
```

#### (2) 脱 `docker.sock` と Zot TLS / Digest 固定 Push (`registry_pusher.go`)
- `tarball.ImageFromPath` により、Docker デーモンを介さず Go プロセス内で `docker save` 形式の `.tar` から OCI Image を読み込む。
- 接続設定：
  - `REGISTRY_CA_CERT_FILE`: `cert-manager` 内部 Root CA 証明書（PEM）を読み込み TLS 検証に使用。
  - `REGISTRY_PUSH_USERNAME` / `REGISTRY_PUSH_PASSWORD`: Zot の `api-pusher` アカウントで Basic 認証を実施。
  - `REGISTRY_INSECURE`: 本番は `false`（HTTPS 必須）、ローカル開発時のみ `true` で HTTP 通信を許可。
- Push 先は `<REGISTRY_URL>/challenges/<challengeID>:<shortComposeHash>` とし、DB の `challenges.image` にはキャッシュ汚染が起きない **`<REGISTRY_URL>/challenges/<challengeID>@sha256:<digest>`** を保存する。

#### (3) k8s Driver のタイプ別 `SecurityContext`・ハードニング仕様 (`k8s/driver.go`)

全チャレンジ Pod に共通適用する設定：
- `AutomountServiceAccountToken: false`
- `EnableServiceLinks: false`
- `SecurityContext` (Pod レベル): `SeccompProfile: RuntimeDefault`
- `RuntimeClassName`: `challenge.RuntimeClass` が指定されていればその値、空なら `cfg.DefaultRuntimeClass`（既定 `"gvisor"`、`"none"` 指定時はフィールド省略）
- `NodeSelector` / `Tolerations`: `cfg.ChallengeNodePool` 設定時、`ctf.io/pool=<pool>` の `NodeSelector` と `NoSchedule` Toleration を付与
- `Resources.Limits`: CPU・メモリに加え `ephemeral-storage`（既定 `1Gi`）を設定

チャレンジタイプ別のコンテナ `SecurityContext`：

| チャレンジタイプ | `runAsNonRoot` / UID | `readOnlyRootFilesystem` | `allowPrivilegeEscalation` | Capabilities (`drop: ["ALL"]` 後の `add`) | 追加ボリューム |
|---|---|---|---|---|---|
| `pwn` | `true` (`1000:1000`) | `true` | `false` | なし（全 Drop） | `/tmp` (`emptyDir`, 上限 `64Mi`) |
| `web_shared` / `web_private` | イメージ依存 | `false` | `false` | `NET_BIND_SERVICE` | なし |
| `ssh` | `false` (`sshd` 起動用) | `false` (`chpasswd` 用) | `false` | `SETUID`, `SETGID`, `SYS_CHROOT`, `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `AUDIT_WRITE`, `KILL`, `NET_BIND_SERVICE` | なし |
| `boot2root` | `false` (`sshd` 起動用) | `false` | **`true`（SUID 昇格用）** | `ssh` と同一 | なし |

#### (4) SSH 内部コールバック保護（NetworkPolicy + インスタンス固有 HMAC トークン）
- **NetworkPolicy**: `reconcileSSHNetworkPolicy` の Egress 先を `ctf-system` 全体から **`NamespaceSelector: {"kubernetes.io/metadata.name": "ctf-system"}` かつ `PodSelector: {"app": "challenge-api"}` かつ `TCP :8080`（内部 API ポート）のみ** に絞り込み、Zot (`:5000`) や PostgreSQL (`:5432`) への到達を完全に遮断する。
- **インスタンス固有トークン**: SSH / Boot2Root Pod 起動時に渡す `INTERNAL_API_TOKEN` 環境変数にはマスターシークレットそのものではなく `HMAC-SHA256(masterSecret, "ctfbasis-instance-v1:" + instanceID)` を注入し、API 側の `InstanceInternalToken` ミドルウェアで URL パラメータ `:id` との一致を定数時間検証する。

#### (5) `web_private` の実装仕様
- `inst-<instanceID>` Namespace を作成し、Deployment (`challenge`) + ClusterIP Service (`challenge:80 -> internalPort`) + NetworkPolicy（Traefik からの Ingress と DNS Egress のみ許可）+ Traefik `IngressRoute` (`Host("inst-<instanceID>.<BASE_DOMAIN>")`) を生成する。
- `DestroyInstance` / TTL `DestroyExpiredInstances` 実行時は、`pwn` / `ssh` と同様に `inst-<instanceID>` Namespace ごと一括削除する。

---

### 2.4 検証・テスト計画

Windows ローカル環境の標準設定（`GOOS` / `CGO_ENABLED` 変更なし）のまま、`api/` ディレクトリで以下を実行して検証する：

```powershell
cd api
sqlc generate
go build ./...
go vet ./...
go test -v -race ./...
```

#### 自動テスト項目
1. **`api/internal/runtime/k8s/driver_test.go`**:
   - `web_shared` / `web_private` / `pwn` / `ssh` / `boot2root` 全 5 タイプの Spawn / Status / Restart / Destroy 動作検証
   - `RuntimeClassName` (`gvisor`)、`NodeSelector` / `Tolerations`、`AutomountServiceAccountToken: false`、`ephemeral-storage` の設定検証
   - `pwn` の非 root (`1000`)・読み取り専用 rootfs・`/tmp` emptyDir・全 Capability Drop の検証
   - `ssh` の NetworkPolicy が `challenge-api:8080` のみを許可し、ポート未指定の `ctf-system` 許可ルールが存在しないことの検証
   - `NodePort` Service に `externalTrafficPolicy: Local` が設定されていることの検証
2. **`api/internal/service/registry_pusher_test.go`**:
   - `httptest.NewTLSServer` + 自己署名 CA + Basic 認証付きインメモリ OCI Registry に対し、`docker save` 形式の tar から直接 Push でき、`@sha256:<digest>` 参照が返ること、認証不一致時にエラーとなることの検証
3. **`api/internal/auth/internal_token_test.go` & `api/internal/router/router_test.go`**:
   - `player` トークンでの Challenge 作成・更新・削除・公開・Artifact アップロードがすべて `403 Forbidden` で拒否され、`author` / `admin` は通過することの検証
   - `AllowSelfRegister: false` 時に `POST /api/auth/register` が `403 Forbidden` となることの検証
   - インスタンス A 用の派生 HMAC トークンではインスタンス B の `/internal/instances/:id/credentials` が `401 Unauthorized` で拒否されることの検証
