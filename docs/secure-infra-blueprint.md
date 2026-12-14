# CTFbasis 3層 Proxmox セキュアインフラ詳細設計書 & 段階構築 Runbook

- **文書バージョン**: 1.1
- **作成日**: 2026-12-07（最終同期: 2026-12-14）
- **対象システム**: CTFbasis（CTFd 独立型 CTF チャレンジ配布・動的インスタンス管理基盤）
- **関連ドキュメント**:
  - 実装計画書: [secure-infra-implementation-plan.md](secure-infra-implementation-plan.md)
  - 作問ガイド（コンテナ制約・`WEB_REQUIRE_NON_ROOT`）: [challenge-authoring-guide.md](challenge-authoring-guide.md)
  - CTFd SSO 契約仕様（HMAC + Redis `nonce`）: [ctfd-sso-contract.md](ctfd-sso-contract.md)
  - ローカル `k3d` 境界検証手順書: [local-k3d-verification.md](local-k3d-verification.md)
  - 現状調査・セキュリティ監査レポート: [history/status-and-security-audit.md](history/status-and-security-audit.md)
  - リポジトリ横断 整合性・リスク監査レポート: [repo-consistency-audit-2026-12-11.md](repo-consistency-audit-2026-12-11.md)

---

## 目次

1. [全体アーキテクチャと 5 段階多層防御モデル](#1-全体アーキテクチャと-5-段階多層防御モデル)
2. [Proxmox VE 3層クラスタ + CTFd VM スペック & ノード設計表](#2-proxmox-ve-3層クラスタ--ctfd-vm-スペック--ノード設計表)
3. [Proxmox Firewall ルール表 & 外部公開・ドメイン分離設計](#3-proxmox-firewall-ルール表--外部公開ドメイン分離設計)
4. [Zot OCI Registry + cert-manager 内部 Root CA & Worker registries.yaml 設定](#4-zot-oci-registry--cert-manager-内部-root-ca--worker-registriesyaml-設定)
5. [サンドボックス・CNI・Admission・監視設定例](#5-サンドボックスcniadmission監視設定例)
6. [IaC ディレクトリ構成・2段階 Helmfile・ArgoCD（任意オプション）](#6-iac-ディレクトリ構成2段階-helmfileargocd任意オプション)
7. [Phase 1 〜 Phase 6 段階構築手順書（Runbook）& 検証チェックリスト](#7-phase-1--phase-6-段階構築手順書runbook-検証チェックリスト)
8. [付録: ローカル dev-k3d 互換設定 & 環境変数リファレンス](#8-付録-ローカル-dev-k3d-互換設定--環境変数リファレンス)

---

## 1. 全体アーキテクチャと 5 段階多層防御モデル

オンプレミス Proxmox VE 環境において、CTF チャレンジ（特に Pwn / Boot2Root / Web RCE）という**「攻撃者がコンテナ内で任意コード実行（RCE）や権限昇格を行うこと自体が前提」**のワークロードを安全にホストするため、本基盤は **5 段階の多層防御（Defense-in-Depth）** を採用する。

設計上の最重要原則は以下の 3 点である：

1. **特権境界の完全分離**: CTFd（スコアボード）・Control Plane・運営システム（DB / API / Zot Registry）・問題実行ノードを Proxmox VM レベルで物理的に分離し、`/var/run/docker.sock` を一切使用しない。
2. **単一防御の破綻を前提とした多層封じ込め**: Pwn 問題での RCE → コンテナ脱出 → Worker VM の root 奪取という最悪の連鎖を想定し、各層（アプリケーション / サンドボックス / CNI / Kubernetes API / ハイパーバイザ）で独立した遮断境界を設ける。
3. **実践的クラウドネイティブ運用とローカル開発互換の両立**: 本番は Proxmox 上の 3 層 k3s + Cilium + gVisor + Zot で堅牢化し、標準監視は超軽量構成（`metrics-server` + `/admin` + Cilium Hubble）を採用する（Prometheus/Grafana/Loki/Tetragon および ArgoCD は任意オプション）。ローカル開発環境（`dev-k3d` 擬似 3 層クラスタ）では Kustomize overlay と環境変数切替のみでそのまま動作する設計とする。

### 1.1 全体トポロジー図（Proxmox VE 3層 k3s クラスタ ＋ CTFd 別 VM）

```mermaid
flowchart TB
    subgraph Internet["インターネット / 参加者・作問者"]
        Player["参加者<br/>(Browser / nc / ssh)"]
        Author["問題作成者 / 運営<br/>(Browser)"]
    end

    CF["Cloudflare Edge<br/>・運営系: ctf.example.org / portal.example.org / api.example.org<br/>・問題専用別ドメイン: *.challs-xxx.com"]
    Router["部室 / 自宅ルーター<br/>Port Forward: TCP 30000-32767 のみ<br/>(play.challs-xxx.com / DNS Only)"]

    subgraph Proxmox["オンプレミス Proxmox VE (Proxmox Firewall による VM 外側 NIC ホワイトリスト制御)"]
        LAN["部内 / 自宅 LAN (RFC1918)<br/>Proxmox 管理 UI :8006<br/>※Challenge VM から完全遮断"]

        CTFd["CTFd VM (10.10.20.10)<br/>別VM・k8s/コンテナ権限ゼロ<br/>スコアボード / フラグ検証 / HMAC SSO"]

        subgraph K3S["k3s 3層クラスタ (Cilium eBPF CNI / kube-proxy 置換)"]
            subgraph CP["Tier 1: Control-Plane 専任 VM (10.10.20.11 / k3s server)"]
                APIServer["kube-apiserver / etcd<br/>・NodeRestriction 有効<br/>・ValidatingAdmissionPolicy 強制<br/>・Taint: control-plane:NoSchedule"]
            end

            subgraph SYS_VM["Tier 2: System Worker VM (10.10.20.20 / ctf.io/pool=system:NoSchedule)"]
                CFD["cloudflared + Traefik Ingress<br/>(運営系 + 問題 Web プロキシ)"]
                subgraph NS_SYS["Namespace: ctf-system (Ingress NetworkPolicy 保護)"]
                    Web["web (Next.js)"]
                    API["challenge-api (Go/Echo :8080)<br/>・go-containerregistry (脱 docker.sock)<br/>・インスタンス別 HMAC-SHA256 トークン"]
                    DB[("PostgreSQL :5432")]
                    Redis[("Redis :6379<br/>(--requirepass / RateLimit / SSO nonce)")]
                    Zot["Zot OCI Registry :5000 (TLS必須)<br/>・api-pusher: Push/Pull可<br/>・node-puller: Pull専用"]
                    CM["cert-manager<br/>(内部 Root CA)"]
                end
                subgraph NS_MON["Namespace: monitoring (任意オプション)"]
                    Obs["標準: metrics-server + /admin + Hubble<br/>任意拡張: Prometheus + Grafana + Loki + Alloy"]
                end
            end

            subgraph CHALL_VM["Tier 3: Challenge Worker VM群 (10.10.20.31-32 / ctf.io/pool=challenge:NoSchedule)"]
                Kubelet["containerd + gVisor (runsc)<br/>・registries.yaml (内部CA + node-puller)<br/>・--pod-max-pids=256"]
                Tet["Tetragon (任意オプション: eBPF 脱出検知)"]
                subgraph NS_CHALL["Namespace: ctf-shared / inst-&lt;id&gt; (CiliumClusterwideNetworkPolicy 隔離)"]
                    WebPod["web_shared / web_private Pod<br/>(RuntimeClass: gvisor)"]
                    PwnPod["pwn Pod (1 User = 1 gVisor Pod)<br/>(UID 1000 socat / RO rootfs / 全Cap Drop)"]
                    SSHPod["ssh / boot2root Pod<br/>(NodePort + インスタンス別HMACトークン)"]
                end
            end
        end
    end

    Author -- "HTTPS (portal/api)" --> CF
    Player -- "HTTPS (ctf / portal / *.challs-xxx.com)" --> CF
    CF -- "Cloudflare Tunnel" --> CTFd
    CF -- "Cloudflare Tunnel" --> CFD
    CFD --> Web --> API
    CFD -- "Cilium VXLAN 経由プロキシ" --> WebPod

    Player -- "素の nc (30000-31000) / ssh (32000-32767)" --> Router
    Router -- "Challenge VM のみに転送<br/>(externalTrafficPolicy: Local)" --> PwnPod
    Router -- "Challenge VM のみに転送<br/>(externalTrafficPolicy: Local)" --> SSHPod

    API -- "HTTPS Push (api-pusher / Digest固定)" --> Zot
    Kubelet -- "HTTPS Pull専用 (node-puller)" --> Zot
    API -- "client-go (最小権限RBAC + VAP)" --> APIServer
    SSHPod -- "POST /internal/instances/:id/credentials<br/>(ctf-system app=challenge-api TCP:8080 のみ)" --> API
    CHALL_VM -. "Proxmox FW で明示 DROP" .-> LAN
    CHALL_VM -. "Proxmox FW で明示 DROP" .-> CTFd
```

### 1.2 5 段階多層防御モデルと脅威・境界防御マトリクス

```mermaid
flowchart LR
    L1["Layer 1: プロセス / Pod<br/>非root UID 1000<br/>RO rootfs / 全Cap Drop<br/>Seccomp / PID・容量制限<br/>インスタンス別HMAC"]
    L2["Layer 2: サンドボックス<br/>gVisor (runsc) 既定<br/>ユーザー空間カーネル隔離<br/>Kata / runc 問題別切替"]
    L3["Layer 3: クラスタ網 (CNI)<br/>Cilium eBPF + CCNP<br/>Pod間・RFC1918・メタデータ遮断<br/>SSH Egress :8080限定"]
    L4["Layer 4: Control Plane<br/>3層Taint / NodeRestriction<br/>ValidatingAdmissionPolicy<br/>PSA baseline + Zot RBAC"]
    L5["Layer 5: ハイパーバイザ<br/>Proxmox Firewall (VM外側)<br/>Challenge VM ホワイトリスト<br/>標準Hubble / 任意Tetragon+Loki"]

    L1 --> L2 --> L3 --> L4 --> L5
```

| 想定攻撃シナリオ / 脅威 | 防御レイヤー | 具体的な防御機構 | 突破された場合の次段封じ込め |
|---|---|---|---|
| **Pwn / Web での RCE・シェル奪取** | Layer 1 (Pod / OS) | `pwn-base` の非 root `socat` (`UID 1000:1000`)、`readOnlyRootFilesystem: true`、`/tmp` `emptyDir` (`64Mi`)、全 Capability Drop、`--pod-max-pids=256`、`ephemeral-storage: 1Gi`、`automountServiceAccountToken: false`、`enableServiceLinks: false` | ホストカーネル攻撃を試みても Layer 2 (gVisor) がシステムコールを捕捉・隔離 |
| **Linux カーネル脆弱性によるコンテナ脱出** | Layer 2 (Sandbox) | 標準 `RuntimeClass: gvisor` (`runsc`) によりホストカーネルへの直接 syscall を遮断。必要に応じ問題ごとに `kata` / `runc` を選択可能 | 万一 gVisor/runc を突破し Challenge Worker VM の root を奪っても Layer 4/5 が制御 |
| **Pod 内からの横展開（他問題・DB・Registry・LAN 探索）** | Layer 3 (Cilium / NetworkPolicy) | `CiliumClusterwideNetworkPolicy` (CCNP) による RFC1918 / `169.254.0.0/16` / Control-Plane 遮断。`inst-*` Namespace ごとの `NetworkPolicy`（SSH のみ `ctf-system` 内の `app: challenge-api` TCP `8080` を許可）。`ctf-system` 側 Ingress `NetworkPolicy` による二重防御 | VM 内 root 権限で Cilium eBPF プログラムを改ざん・無効化されても Layer 5 (Proxmox FW) が VM 外側で遮断 |
| **SSH コンテナ内の `INTERNAL_API_TOKEN` 奪取による他インスタンス妨害** | Layer 1 (App / Auth) | インスタンス固有の派生トークン `HMAC-SHA256(INTERNAL_API_TOKEN, "ctfbasis-instance-v1:" + instanceID)` を注入し、API 側 `InstanceInternalToken` ミドルウェアで `:id` と定数時間検証 | 奪取したトークンは当該インスタンス ID 以外で常に `401 Unauthorized` |
| **侵害された Challenge Worker からの k8s 権限昇格・他ノード侵害** | Layer 4 (Control Plane / Zot) | `NodeRestriction` により kubelet は自ノードの Pod 以外を変更不可。`ctf.io/pool=system:NoSchedule` / `control-plane:NoSchedule` と VAP `require-system-pool-selector` により運営 Pod は Challenge VM に配置されない。Zot は `node-puller`（`challenges/**` Pull 専用）のためイメージ改ざん・削除不可 | 仮に Worker VM が完全侵害されても運営系 Pod・DB・他問題イメージ改ざん不可 |
| **侵害された `challenge-api` による特権 Pod 作成・`kube-system` 改ざん** | Layer 4 (Admission) | `docker.sock` を完全撤廃（`go-containerregistry` 直接 Push）。`ValidatingAdmissionPolicy` (CEL) により `challenge-api` SA の操作先を `ctf-shared` / `inst-*` のみに限定し（`restrict-challenge-api-scope`）、`privileged` / `hostNetwork` / `hostPID` / `hostIPC` / `hostPath` / `hostPort` / `procMount: Unmasked` / 危険 Capability を API Server レベルで拒否（`deny-privileged-challenge-pods`） | RBAC の限界を Admission 層で強制補完し、クラスタ乗っ取りを阻止 |
| **悪意ある `player` による問題作成・巨大 tar DoS・自己登録/リプレイ/インスタンス枯渇** | Layer 1 (App / API) | Challenge 作成・変更・公開・Artifact 登録系 6 エンドポイントを `RequireRoles("author", "admin")` で保護。`http.MaxBytesReader`（`MAX_ARTIFACT_MB`, 既定 `512` MB）で `413` 返却。`MAX_INSTANCES_PER_USER`・`MAX_TOTAL_INSTANCES`（既定 `100`）と Redis レート制限（`--requirepass` 保護）でリソース枯渇を抑止。本番は `ALLOW_SELF_REGISTER=false`・`COOKIE_SECURE=true`（`HttpOnly` リフレッシュ Cookie）＋ CTFd SSO Redis `nonce` リプレイ防止 | API ゲートウェイ層で不正リクエスト・DoS・リプレイを即座に拒否 |
| **Challenge Worker VM 完全乗っ取り後の部内 LAN / Proxmox / CTFd 攻撃** | Layer 5 (Hypervisor / 検知) | **Proxmox Firewall**（VM 外側 vNIC でのホワイトリスト制御）が `:8006`・RFC1918 LAN・CTFd・PostgreSQL `:5432`・Redis `:6379` を物理ホスト側で遮断。標準で Cilium Hubble による通信 Drop 可視化を備え、任意オプションで **Tetragon** + **Loki** によるホスト異常検知・長期監査保全を追加可能 | 被害を単一の Challenge Worker VM 内に局所化し、VM スナップショット復元または破棄再構築で迅速復旧 |

### 1.3 バックエンド実装との連携契約（整合性仕様）

本インフラ設計は CTFbasis バックエンド（`api/`）およびベースイメージ（`challenge-base-images/`）の以下の実装契約に 100% 準拠する：

- **Node Pool ラベル / Taint キー**:
  - 運営系ノード: `ctf.io/pool=system`（Taint: `ctf.io/pool=system:NoSchedule`）
  - 問題実行ノード: `ctf.io/pool=challenge`（Taint: `ctf.io/pool=challenge:NoSchedule`）
  - バックエンドは環境変数 `CHALLENGE_NODE_POOL=challenge` 指定時、全チャレンジ Pod に `nodeSelector: {"ctf.io/pool": "challenge"}` と `NoSchedule` Toleration を自動付与する。
- **RuntimeClass 解決ルール**:
  - DB `challenges.runtime_class` は `''` / `'gvisor'` / `'runc'` / `'kata'` の 4 値を許容する。
  - 問題側が未指定（`''`）の場合、サーバー既定値 `DEFAULT_RUNTIME_CLASS`（既定 `gvisor`）を適用する。
  - 値が `none` または空の場合は `spec.runtimeClassName` フィールドを省略する（ローカル `dev-k3d` 互換）。
- **OCI イメージ参照と Digest 固定**:
  - `challenge-api` は `go-containerregistry` により `docker save` 形式の `.tar` を `<REGISTRY_URL>/challenges/<challengeID>:<shortComposeHash>` へ直接 Push し、DB の `challenges.image` には不変参照 **`<REGISTRY_URL>/challenges/<challengeID>@sha256:<digest>`** を保存する。
- **SSH / Boot2Root 内部コールバック**:
  - 接続先: `INTERNAL_API_BASE_URL`（既定 `http://challenge-api.ctf-system.svc.cluster.local:8080`）
  - NetworkPolicy 許可対象: `kubernetes.io/metadata.name: ctf-system` かつ `app: challenge-api` の `TCP/8080` のみ。
  - 認証: `X-Internal-Token` ヘッダに `HMAC-SHA256(INTERNAL_API_TOKEN, "ctfbasis-instance-v1:" + instanceID)` を付与。
- **チャレンジタイプ別コンテナ `SecurityContext` プロファイル**:
  - 全タイプ共通: `automountServiceAccountToken: false`, `enableServiceLinks: false`, Pod `seccompProfile: RuntimeDefault`, `resources.limits.ephemeral-storage: 1Gi`
  - `pwn`: `runAsNonRoot: true` (`1000:1000`), `readOnlyRootFilesystem: true`, `allowPrivilegeEscalation: false`, `drop: ["ALL"]`（Add なし）, `/tmp` `emptyDir` (`64Mi`), `pwn-base` 非 root `socat`（`max-children=16`, `timeout=60s`）
  - `web_shared` / `web_private`: `readOnlyRootFilesystem: false`, `allowPrivilegeEscalation: false`, `drop: ["ALL"]`, `add: ["NET_BIND_SERVICE"]`（既定は `WEB_REQUIRE_NON_ROOT=false`、`WEB_REQUIRE_NON_ROOT=true` を設定すると `runAsNonRoot: true` を強制。作問時のベースイメージ選択・ポート規約は [challenge-authoring-guide.md](challenge-authoring-guide.md) を参照）
  - `ssh`: `runAsNonRoot: false`, `readOnlyRootFilesystem: false`, `allowPrivilegeEscalation: false`, `drop: ["ALL"]`, `add: ["SETUID", "SETGID", "SYS_CHROOT", "CHOWN", "DAC_OVERRIDE", "FOWNER", "AUDIT_WRITE", "KILL", "NET_BIND_SERVICE"]`
  - `boot2root`: `ssh` と同一 + **`allowPrivilegeEscalation: true`**（SUID 昇格問題用）
- **認証 Cookie・Redis・全体クォータ**:
  - `refresh_token` は JSON レスポンスに含めず、`HttpOnly` Cookie（`ctfbasis_refresh_token`, `SameSite=Lax`, `Path=/api/auth`, `Secure: COOKIE_SECURE`）で配布する。`COOKIE_SECURE` 未設定時の既定は `!DEBUG`（本番 `true`、ローカル `dev-k3d` は `false`）。
  - Redis（`k8s/apps/base/redis.yaml`）は `ctfbasis-secrets` の `REDIS_PASSWORD` が設定されている場合に `--requirepass "$REDIS_PASSWORD"` を自動有効化し、認証/起動レート制限と CTFd SSO `nonce` リプレイ防止（[ctfd-sso-contract.md](ctfd-sso-contract.md)）を担う。
  - 全体の同時稼働インスタンス数は `MAX_TOTAL_INSTANCES`（既定 `100`、`0` で無制限）で制限し、クラスタ資源枯渇を防止する。
- **NodePort トラフィック方針**:
  - `pwn` (`30000-31000`) / `ssh`・`boot2root` (`32000-32767`) の NodePort Service は環境変数 `NODEPORT_EXTERNAL_TRAFFIC_POLICY`（既定 **`Local`**、外部 L4 LB なしの複数 Challenge Worker 構成では `Cluster` を選択可）に従う。

---

## 2. Proxmox VE 3層クラスタ + CTFd VM スペック & ノード設計表

### 2.1 リファレンスネットワーク・IP アドレス設計

本手順書では以下のリファレンスアドレス体系を用いる（実環境に合わせて読み替えること）。

| セグメント / 用途 | CIDR / IP | Bridge / VLAN | 備考 |
|---|---|---|---|
| 部内 / 自宅 LAN（保護対象） | `192.168.1.0/24` | `vmbr0` | ルーター GW `192.168.1.1`。Challenge VM から通信禁止 |
| Proxmox VE 管理 IP | `192.168.1.10/24` | `vmbr0` | Web UI `:8006` / SSH `:22`。Challenge VM から完全遮断 |
| CTF 基盤専用ネットワーク | `10.10.20.0/24` | `vmbr1` (推奨) または専用 VLAN | GW `10.10.20.1`。Proxmox Firewall を全 VM vNIC で有効化 |
| Kubernetes Pod CIDR | `10.42.0.0/16` | Cilium VXLAN (`UDP 8472`) | k3s デフォルト Pod CIDR |
| Kubernetes Service CIDR | `10.43.0.0/16` | Cilium eBPF | CoreDNS: `10.43.0.10` |

> [!TIP]
> 物理 NIC が 1 本の単一 Proxmox ホストでも、Proxmox 内部ブリッジ `vmbr1`（または Linux Bridge + ルーター側 VLAN 20）を作成し、各 VM の vNIC で **Proxmox Firewall (`firewall=1`)** を有効にすれば、L2/L3 レベルの VM 外側ホワイトリスト隔離を確実に実現できる。

### 2.2 VM スペック・ロール・ラベル・Taint 設計表

| VM 名 | IP (`vmbr1`) | 階層 / 役割 | vCPU | RAM | Disk (SSD/NVMe) | NIC / Bridge | OS | k3s 役割 | Node Label | Taint |
|---|---|---|---|---|---|---|---|---|---|---|
| `ctfd-vm` | `10.10.20.10` | **外部 (CTFd)**<br/>スコアボード / SSO 発行 | 2 | 4 GB | 32 GB | `virtio` / `vmbr1` (`firewall=1`) | Ubuntu 24.04 LTS | **非参加**（Docker Compose 単体運用） | なし | なし |
| `k3s-cp-01` | `10.10.20.11` | **Tier 1**<br/>Control-Plane 専任 | 2 | 4 GB | 40 GB | `virtio` / `vmbr1` (`firewall=1`) | Ubuntu 24.04 LTS | `k3s server` (etcd / apiserver / scheduler / controller-manager) | `node-role.kubernetes.io/control-plane=true` | `node-role.kubernetes.io/control-plane:NoSchedule` |
| `k3s-sys-01` | `10.10.20.20` | **Tier 2**<br/>System Worker | 4 | 8 GB | 100 GB (DB/Zot/Loki 永続化) | `virtio` / `vmbr1` (`firewall=1`) | Ubuntu 24.04 LTS | `k3s agent` (`ctf-system`, `monitoring`, `cert-manager`, `traefik`, `cloudflared`) | `ctf.io/pool=system` | `ctf.io/pool=system:NoSchedule` |
| `k3s-chall-01` | `10.10.20.31` | **Tier 3**<br/>Challenge Worker #1 | 4〜8 | 8〜16 GB | 80 GB (イメージ/一時領域) | `virtio` / `vmbr1` (`firewall=1`) | Ubuntu 24.04 LTS | `k3s agent` (gVisor `runsc` + Tetragon、`ctf-shared` / `inst-*`) | `ctf.io/pool=challenge` | `ctf.io/pool=challenge:NoSchedule` |
| `k3s-chall-02` | `10.10.20.32` | **Tier 3 (任意拡張)**<br/>Challenge Worker #2 | 4〜8 | 8〜16 GB | 80 GB | `virtio` / `vmbr1` (`firewall=1`) | Ubuntu 24.04 LTS | `k3s agent` (負荷分散・水平拡張用) | `ctf.io/pool=challenge` | `ctf.io/pool=challenge:NoSchedule` |

> [!IMPORTANT]
> **CPU タイプ設定**: Proxmox VM の CPU タイプは **`host`**（または `x86-64-v3`）に設定すること。特に `k3s-chall-*` で将来 Kata Containers（ネスト仮想化）や gVisor の KVM プラットフォーム（`--platform=kvm`）を利用する場合は `host` + ホスト側 Nested Virtualization 有効化が必要になる（既定の gVisor `systrap` プラットフォームは Nested Virtualization 不要で高速に動作する）。

### 2.3 ノード別 k3s 起動フラグ & kubelet ハードニング設定

#### Tier 1: Control-Plane VM (`k3s-cp-01` — `/etc/rancher/k3s/config.yaml`)

```yaml
# /etc/rancher/k3s/config.yaml
write-kubeconfig-mode: "0600"
node-ip: "10.10.20.11"
tls-san:
  - "10.10.20.11"
  - "k3s-cp-01.internal"
cluster-cidr: "10.42.0.0/16"
service-cidr: "10.43.0.0/16"

# Cilium (eBPF + kube-proxy replacement) および Helmfile 管理の Traefik を使うため内蔵コンポーネントを無効化
# (System Worker の PVC 用に local-storage / local-path-provisioner は有効のまま残す)
flannel-backend: "none"
disable-network-policy: true
disable-kube-proxy: true
disable:
  - traefik
  - servicelb

# Control-Plane ノードに一般 Pod をスケジュールしない
node-taint:
  - "node-role.kubernetes.io/control-plane=true:NoSchedule"

# kube-apiserver セキュリティ強化
kube-apiserver-arg:
  - "enable-admission-plugins=NodeRestriction"
  - "audit-log-path=/var/log/k3s-audit.log"
  - "audit-log-maxage=30"
  - "audit-log-maxbackup=10"
  - "audit-log-maxsize=100"
  - "profiling=false"

kube-controller-manager-arg:
  - "terminated-pod-gc-threshold=100"
  - "profiling=false"

kube-scheduler-arg:
  - "profiling=false"
```

> [!NOTE]
> `local-path-provisioner` はデフォルトで残し、Phase 2 で `nodeSelector: {ctf.io/pool: system}` と `ctf.io/pool=system:NoSchedule` Toleration を付与して Tier 2 System Worker でのみ PVC をプロビジョニングするよう固定する。

#### Tier 2: System Worker VM (`k3s-sys-01` — `/etc/rancher/k3s/config.yaml`)

```yaml
# /etc/rancher/k3s/config.yaml
server: "https://10.10.20.11:6443"
token-file: "/etc/rancher/k3s/node-token"
node-ip: "10.10.20.20"

node-label:
  - "ctf.io/pool=system"
node-taint:
  - "ctf.io/pool=system:NoSchedule"

kubelet-arg:
  - "protect-kernel-defaults=true"
  - "read-only-port=0"
  - "streaming-connection-idle-timeout=5m"
```

#### Tier 3: Challenge Worker VM (`k3s-chall-01` / `k3s-chall-02` — `/etc/rancher/k3s/config.yaml`)

```yaml
# /etc/rancher/k3s/config.yaml
server: "https://10.10.20.11:6443"
token-file: "/etc/rancher/k3s/node-token"
node-ip: "10.10.20.31"   # k3s-chall-02 は 10.10.20.32

node-label:
  - "ctf.io/pool=challenge"
node-taint:
  - "ctf.io/pool=challenge:NoSchedule"

kubelet-arg:
  - "pod-max-pids=256"                  # フォークボムによるホスト PID テーブル枯渇を防止
  - "protect-kernel-defaults=true"
  - "read-only-port=0"
  - "eviction-hard=memory.available<500Mi,nodefs.available<10%,imagefs.available<15%"
  - "image-gc-high-threshold=75"
  - "image-gc-low-threshold=60"
  - "system-reserved=cpu=500m,memory=1Gi,ephemeral-storage=5Gi"
  - "kube-reserved=cpu=500m,memory=1Gi,ephemeral-storage=5Gi"
```

> [!IMPORTANT]
> `protect-kernel-defaults=true` を有効にする場合、各 Worker VM の `/etc/sysctl.d/90-kubelet.conf` に `vm.overcommit_memory=1`, `kernel.panic=10`, `kernel.panic_on_oops=1` を事前設定する必要がある（Phase 2 手順に記載）。

---

## 3. Proxmox Firewall ルール表 & 外部公開・ドメイン分離設計

Proxmox Firewall はハイパーバイザ（物理ホストの `iptables` / `nftables`）側で各 VM の仮想 NIC (`tap<vmid>i0`) の外側パケットをフィルタリングする。そのため、**仮に Challenge Worker VM の root 権限が奪取され、ゲスト OS 内の Cilium / `nftables` を停止されたとしても、ハイパーバイザ境界の通信遮断は突破できない**。

### 3.1 Proxmox Firewall 共通設定・IPSet 定義（Datacenter レベル）

Datacenter レベル (`/etc/pve/firewall/cluster.fw`) で以下を定義する：

- **Datacenter Firewall**: `enable: 1`
- **デフォルトポリシー**:
  - Host レベル: `IN: DROP`, `OUT: ACCEPT`（管理端末 IP からの `:8006` / `:22` のみ許可）
  - **Challenge Worker VM**: **`IN: DROP`, `OUT: DROP`**（完全ホワイトリスト方式）
  - System Worker / Control-Plane / CTFd VM: `IN: DROP`, `OUT: ACCEPT`（または必要宛先のみホワイトリスト）

#### IPSet 定義一覧

| IPSet 名 | 含まれる CIDR / IP | 用途 |
|---|---|---|
| `admin-mgmt` | `192.168.1.50/32`（運営者管理端末） | Proxmox `:8006` / VM SSH 管理アクセス元 |
| `proxmox-host` | `192.168.1.10/32`, `10.10.20.1/32` | Proxmox ホスト管理 IP およびゲートウェイ |
| `rfc1918-lan` | `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `169.254.0.0/16` | 内部プライベート網・リンクローカル（Challenge VM からの到達禁止対象） |
| `ctfd-vm` | `10.10.20.10/32` | CTFd VM |
| `k3s-cp` | `10.10.20.11/32` | Tier 1 Control-Plane VM |
| `k3s-sys` | `10.10.20.20/32` | Tier 2 System Worker VM |
| `k3s-chall` | `10.10.20.31/32`, `10.10.20.32/32` | Tier 3 Challenge Worker VM 群 |

### 3.2 Proxmox Host レベル Firewall ルール表 (`/etc/pve/nodes/<node>/host.fw`)

| 順序 | DIRECTION | ACTION | SOURCE | DEST | PROTO/PORT | 目的 |
|---|---|---|---|---|---|---|
| 1 | `IN` | `ACCEPT` | `+admin-mgmt` | `192.168.1.10` | `TCP 8006` | 運営端末からの Proxmox Web UI アクセス |
| 2 | `IN` | `ACCEPT` | `+admin-mgmt` | `192.168.1.10` | `TCP 22` | 運営端末からの Proxmox SSH 管理 |
| 3 | `IN` | `DROP` | `+k3s-chall` | `ANY` | `ANY` | Challenge Worker VM から Proxmox ホストへの全通信を明示遮断（`:8006` / `:22` / `:3128` 等） |
| 4 | `IN` | `DROP` | `ANY` | `ANY` | `ANY` | デフォルト拒否（ログ有効化 `log: warning`） |

### 3.3 Tier 3: Challenge Worker VM (`k3s-chall-01` / `k3s-chall-02`) Firewall ルール表

> [!CAUTION]
> Challenge Worker VM は **`policy_in: DROP` かつ `policy_out: DROP`** とし、以下のホワイトリストと明示遮断ルールを適用する。ルールは上から順に評価されるため、**明示 DROP を先頭に配置し、その下に必要最小限の ACCEPT を並べる**。

| 順序 | DIRECTION | ACTION | SOURCE | DEST | PROTO/PORT | 目的 |
|---|---|---|---|---|---|---|
| **1** | `OUT` | **`DROP`** | `SELF` | `+proxmox-host` | `ANY` (`TCP 8006` 含む) | Proxmox 管理画面・ホスト OS への通信を最優先遮断 |
| **2** | `OUT` | **`DROP`** | `SELF` | `+ctfd-vm` | `ANY` | CTFd VM への一切の通信を遮断 |
| **3** | `OUT` | **`DROP`** | `SELF` | `+k3s-sys` | `TCP 5432,6379,22` | System Worker 上の PostgreSQL (`:5432`)・Redis (`:6379`)・SSH (`:22`) を明示遮断 |
| **4** | `OUT` | **`DROP`** | `SELF` | `+k3s-cp` | `TCP 2379:2380,22` | Control-Plane の etcd (`:2379-2380`)・SSH (`:22`) を明示遮断 |
| **5** | `OUT` | **`DROP`** | `SELF` | `+k3s-chall` | `ANY` | Challenge Worker VM 間の不要な横方向通信を遮断（同一 Tier 内の横展開抑止） |
| **6** | `OUT` | `ACCEPT` | `SELF` | `+k3s-cp` | `TCP 6443` | kubelet / Cilium agent から kube-apiserver への接続 |
| **7** | `OUT` | `ACCEPT` | `SELF` | `+k3s-sys` | `TCP 5000` | containerd (`registries.yaml`) から Zot OCI Registry (TLS) への Pull 専用通信 |
| **8** | `OUT` | `ACCEPT` | `SELF` | `+k3s-sys` | `TCP 8080` | `challenge-api` 内部コールバック先（Pod 経由は #9 の VXLAN 内で Cilium NP が `:8080` のみ許可、直接到達構成時の明示枠） |
| **9** | `OUT` | `ACCEPT` | `SELF` | `+k3s-sys` | `UDP 8472` | Cilium VXLAN オーバーレイ（Traefik 応答・SSH Pod → `challenge-api:8080`・CoreDNS・Loki 送信）※Geneve 採用時は `UDP 6081` |
| **10** | `OUT` | `ACCEPT` | `SELF` | `+k3s-cp`, `+k3s-sys` | `TCP 4240`, `ICMP` | Cilium ノード間ヘルスチェック |
| **11** | `OUT` | `ACCEPT` | `SELF` | `10.10.20.1` (GW DNS) | `UDP 53`, `TCP 53` | VM ホスト OS 最小限の DNS 解決（運用中は不要なら無効化可） |
| **12** | `OUT` | **`DROP`** | `SELF` | `+rfc1918-lan` | `ANY` | 部内 LAN (`192.168.0.0/16`, `10.0.0.0/8`, `172.16.0.0/12`, `169.254.0.0/16`) への全通信を遮断 |
| **13** | `OUT` | **`DROP`** | `SELF` | `ANY` | `ANY` | 本番大会中のインターネット向け外向き通信をデフォルト遮断（リバースシェル防止。※パッケージ導入メンテ時のみ一時的に TCP 443 を開放） |
| **14** | `IN` | `ACCEPT` | `ANY` (非 `+rfc1918-lan` 推奨) | `SELF` | `TCP 30000:31000` | ルーター転送による Pwn チャレンジ (`nc`) 接続受入 |
| **15** | `IN` | `ACCEPT` | `ANY` (非 `+rfc1918-lan` 推奨) | `SELF` | `TCP 32000:32767` | ルーター転送による SSH / Boot2Root チャレンジ接続受入 |
| **16** | `IN` | `ACCEPT` | `+k3s-sys` | `SELF` | `UDP 8472` | Cilium VXLAN オーバーレイ（Traefik → Web 問題 Pod、CoreDNS 応答） |
| **17** | `IN` | `ACCEPT` | `+k3s-cp`, `+k3s-sys` | `SELF` | `TCP 10250` | kube-apiserver (`logs`/`exec`)・Prometheus による kubelet 通信 |
| **18** | `IN` | `ACCEPT` | `+k3s-sys` | `SELF` | `TCP 4244,4240,9100,9962,2112` | Hubble Peer (`4244`), Cilium Health (`4240`), node-exporter (`9100`), Cilium metrics (`9962`), Tetragon metrics (`2112`) |
| **19** | `IN` | `ACCEPT` | `+admin-mgmt` | `SELF` | `TCP 22` | 運営端末からの緊急 SSH 保守 |
| **20** | `IN` | **`DROP`** | `ANY` | `SELF` | `ANY` | デフォルト拒否（`log: info`） |

> [!NOTE]
> **Cilium VXLAN (`UDP 8472`) と L4 制御の役割分担**:
> 複数ノード間の Pod 間通信（例: Challenge Worker 上の SSH Pod → System Worker 上の `challenge-api:8080`、または System Worker 上の Traefik → Challenge Worker 上の Web Pod）は、`UDP 8472` でカプセル化されてノード間を流れる。
> 「Challenge VM 内のどの Pod が System VM 内のどの Pod/ポートと通信できるか」は **Cilium NetworkPolicy** と **`ctf-system` 側の Ingress NetworkPolicy**（System Worker 側カーネルの eBPF で検証されるため、Challenge Worker が乗っ取られても改ざん不能）によって厳密に制御される。さらに Proxmox Firewall 側で PostgreSQL `:5432` 等への直接通信も遮断しているため二重の境界が成立する。

### 3.4 Tier 1 / Tier 2 / CTFd VM の主要 Firewall ルール表

| 対象 VM | DIRECTION | ACTION | SOURCE | DEST | PROTO/PORT | 目的 |
|---|---|---|---|---|---|---|
| **`k3s-cp-01`** (Control-Plane) | `IN` | `ACCEPT` | `+k3s-sys`, `+k3s-chall`, `+admin-mgmt` | `SELF` | `TCP 6443` | kube-apiserver API アクセス |
| `k3s-cp-01` | `IN` | `ACCEPT` | `+k3s-sys`, `+k3s-chall` | `SELF` | `UDP 8472`, `TCP 4240` | Cilium VXLAN / Health |
| `k3s-cp-01` | `IN` | `ACCEPT` | `+admin-mgmt` | `SELF` | `TCP 22` | 管理 SSH |
| `k3s-cp-01` | `IN` | `DROP` | `ANY` | `SELF` | `ANY` | デフォルト拒否（etcd `2379-2380` 含め外部非公開） |
| **`k3s-sys-01`** (System Worker) | `IN` | `ACCEPT` | `+k3s-chall` | `SELF` | `TCP 5000` | Zot OCI Registry TLS Pull 受入 |
| `k3s-sys-01` | `IN` | `ACCEPT` | `+k3s-chall`, `+k3s-cp` | `SELF` | `UDP 8472`, `TCP 4240` | Cilium VXLAN / Health |
| `k3s-sys-01` | `IN` | `ACCEPT` | `+k3s-cp` | `SELF` | `TCP 10250` | kube-apiserver → kubelet |
| `k3s-sys-01` | `IN` | `ACCEPT` | `+admin-mgmt` | `SELF` | `TCP 22` | 管理 SSH |
| `k3s-sys-01` | `IN` | `DROP` | `+k3s-chall` | `SELF` | `TCP 5432,6379,22` | Challenge VM から DB/Redis/SSH への到達を明示遮断 |
| `k3s-sys-01` | `IN` | `DROP` | `ANY` | `SELF` | `ANY` | デフォルト拒否（外部 HTTP/HTTPS は `cloudflared` の外向きトンネル経由のため IN 開放不要） |
| `k3s-sys-01` | `OUT` | `ACCEPT` | `SELF` | `ANY` | `TCP 443,7844`, `UDP 7844` | Cloudflare Tunnel 接続・イメージ取得・更新 |
| **`ctfd-vm`** (CTFd) | `IN` | `ACCEPT` | `+admin-mgmt` | `SELF` | `TCP 22` | 管理 SSH（Web 公開は `cloudflared` 経由で IN ポート開放不要） |
| `ctfd-vm` | `IN` | `DROP` | `+k3s-chall`, `+k3s-sys`, `+k3s-cp` | `SELF` | `ANY` | k3s クラスタ全ノードから CTFd への内部到達を遮断 |
| `ctfd-vm` | `IN` | `DROP` | `ANY` | `SELF` | `ANY` | デフォルト拒否 |

### 3.5 外部公開・ルーターポートフォワード・ドメイン分離設計

#### (1) ルーターのポートフォワード（Raw TCP / SSH 用）

Cloudflare Tunnel の無料プランでは任意の生 TCP (`nc` / `ssh`) を一般参加者にクライアント不要で公開できないため、`pwn` と `ssh` / `boot2root` はルーターのポートフォワードで直接公開する。

| 項目 | 設定値 | 設計理由 |
|---|---|---|
| 接続先ドメイン (`CONNECT_HOST`) | `play.challs-xxx.com` | Cloudflare DNS で **Proxy OFF（グレー雲 / DNS Only）** に設定しグローバル IP を返す |
| ルーター転送範囲 | `TCP 30000-31000` (Pwn)<br/>`TCP 32000-32767` (SSH / Boot2Root)<br/>※一括ルールなら `TCP 30000-32767` | `k8s/platform/traefik/values.yaml` で不要な `30000`/`32000` エントリポイントを持たない構成。`31001-31999` は予約帯域とし基盤サービスを置かない |
| 転送先 IP | **`k3s-chall-01` (`10.10.20.31`) のみ** | Control-Plane (`10.10.20.11`) や System Worker (`10.10.20.20`) には一切外部ポートを転送しない |
| Service 設定 | `externalTrafficPolicy: Local` | 参加者の実送信元 IP を保持しつつ、対象 Pod が稼働する Challenge Worker のみで応答する |

> [!TIP]
> **Challenge Worker を 2 台以上 (`k3s-chall-01`, `k3s-chall-02`) にスケールする場合の注意点**:
> `externalTrafficPolicy: Local` では、着信したノード上に該当 Pod が存在しない場合パケットが破棄される。Challenge Worker が 1 台の場合はそのまま `10.10.20.31` へ転送すればよいが、2 台以上へ水平拡張する場合は以下のいずれかを選択する：
> 1. **推奨（シンプル）**: Challenge Worker 2 台の前に専用の超軽量 L4 リバースプロキシ（または Cilium DSR / `externalTrafficPolicy: Cluster` + Proxmox FW で Challenge Worker 間 VXLAN のみ許可）を配置する。
> 2. **実 IP 保持 + 複数台構成**: `externalTrafficPolicy: Local` を維持しつつ、Cilium BGP/L2 + Keepalived またはルーターの ECMP / ヘルスチェック付き L4 LB（例: HAProxy の `send-proxy` なし透過転送）で、対象ポートが LISTEN している Challenge Worker へ振り分ける。

#### (2) Cloudflare Tunnel とドメイン分離設計

Web 問題の XSS や同一サイト Cookie 汚染によって運営ポータルや CTFd のセッションが奪取されるリスク（監査項目 C-13）を排除するため、**運営系ドメインと問題専用ドメインを完全に別ドメイン（別 eTLD+1）へ分離**する。

| 用途 | ドメイン例 | 配置・接続先 | Cookie / オリジン隔離 |
|---|---|---|---|
| **CTFd スコアボード** | `ctf.example.org` | `ctfd-vm` 上の専用 `cloudflared` → `http://localhost:8000` | CTFd 独自セッション |
| **CTFbasis 運営ポータル (UI)** | `portal.example.org` | `k3s-sys-01` 上の `cloudflared` → Traefik → `web.ctf-system.svc.cluster.local:3000` | `access_token` は `portal.example.org` オリジン管理、`refresh_token` は `HttpOnly; SameSite=Lax; Path=/api/auth; Secure` Cookie（`COOKIE_SECURE=true`） |
| **CTFbasis Backend API** | `api.example.org` | `k3s-sys-01` 上の `cloudflared` → Traefik → `challenge-api.ctf-system.svc.cluster.local:8080` | `ALLOWED_ORIGINS=https://portal.example.org` |
| **Web 問題（共有・個人）** | `*.challs-xxx.com` (`BASE_DOMAIN=challs-xxx.com`)<br/>・共有: `web-<challengeID>.challs-xxx.com`<br/>・個人: `inst-<instanceID>.challs-xxx.com` | `k3s-sys-01` 上の `cloudflared` → Traefik → Cilium VXLAN → `ctf-shared` / `inst-*` Pod | 別 eTLD+1 のため `example.org` の Cookie・Storage へ一切干渉不可 |

#### Cloudflare Tunnel (`cloudflared`) Ingress ルール例（`k3s-sys-01` 配置）

`cloudflared` Deployment（`k8s/apps/overlays/prod-proxmox/cloudflared.yaml`）は Secret `cloudflared-token` のキー `TUNNEL_TOKEN` を参照して Cloudflare Zero Trust へ接続する。Cloudflare ダッシュボード側（リモート管理 Tunnel）の公開ホスト名ルールは以下のとおり Traefik の `web` エントリポイント（HTTP `:80`）へ転送する：

```yaml
# Cloudflare Tunnel リモート管理 Ingress ルール例（Deployment: k8s/apps/overlays/prod-proxmox/cloudflared.yaml）
ingress:
  - hostname: portal.example.org
    service: http://traefik.kube-system.svc.cluster.local:80
  - hostname: api.example.org
    service: http://traefik.kube-system.svc.cluster.local:80
  - hostname: "*.challs-xxx.com"
    service: http://traefik.kube-system.svc.cluster.local:80
  - service: http_status:404
```

> [!NOTE]
> `cloudflared` は Cloudflare Edge で外部 HTTPS を終端し、クラスタ内部では Traefik の HTTP エントリポイント（`web` / `:80`）へ転送する。これに合わせて `prod-proxmox` の `IngressRoute` は `entryPoints: ["web"]`（`tls: {}` なし、`portal.example.org` では `PathPrefix('/api')` を `priority: 20` で `challenge-api:8080` へもルーティング）とし、`challenge-api` には `INGRESS_ENTRYPOINT=web`・`INGRESS_TLS_ENABLED=false`・`INGRESS_URL_SCHEME=https` を設定する。また `cloudflared` Pod 自体に `nodeSelector: {ctf.io/pool: system}` と `tolerations` を付与し、Challenge Worker へ絶対にスケジュールされないようにする（`cloudflared-token` の漏洩防止）。

---

## 4. Zot OCI Registry + `cert-manager` 内部 Root CA & Worker `registries.yaml` 設定

素の `registry:2` の Basic 認証では「Push 権限と Pull 専用権限の分離」ができず、Worker ノードの認証情報が漏洩すると他問題イメージの改ざんや `/v2/_catalog` による全問題列挙が可能になってしまう。本構成では軽量 OCI ネイティブレジストリの **Zot** と **`cert-manager` 内部 Root CA** を組み合わせ、TLS 暗号化と RBAC 分離を実現する。

### 4.1 `cert-manager` 内部自己署名 Root CA & Zot 証明書マニフェスト

`k8s/platform/cert-manager/internal-ca.yaml`:

```yaml
# 1. 自己署名 Bootstrap ClusterIssuer
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: ctf-selfsigned-bootstrap
spec:
  selfSigned: {}
---
# 2. 内部 Root CA 証明書（有効期限 5 年）
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: ctf-internal-root-ca
  namespace: cert-manager
spec:
  isCA: true
  commonName: ctfbasis-internal-root-ca
  secretName: ctf-internal-root-ca-secret
  duration: 43800h    # 5年
  renewBefore: 8760h  # 1年前更新
  privateKey:
    algorithm: ECDSA
    size: 256
  issuerRef:
    name: ctf-selfsigned-bootstrap
    kind: ClusterIssuer
    group: cert-manager.io
---
# 3. 内部 Root CA による署名用 ClusterIssuer
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: ctf-internal-ca-issuer
spec:
  ca:
    secretName: ctf-internal-root-ca-secret
---
# 4. Zot OCI Registry サーバー証明書（Pod 内 DNS 名 + System Worker 内部 IP の両方を SAN に含める）
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: zot-tls-cert
  namespace: ctf-system
spec:
  secretName: zot-tls-secret
  duration: 8760h     # 1年
  renewBefore: 720h   # 30日前自動更新
  privateKey:
    algorithm: ECDSA
    size: 256
  usages:
    - server auth
  dnsNames:
    - zot
    - zot.ctf-system
    - zot.ctf-system.svc
    - zot.ctf-system.svc.cluster.local
  ipAddresses:
    - 10.10.20.20     # Tier 2 System Worker VM 内部 IP（Worker containerd からの接続先）
  issuerRef:
    name: ctf-internal-ca-issuer
    kind: ClusterIssuer
    group: cert-manager.io
```

> [!IMPORTANT]
> `zot-tls-cert` の SAN に **`dnsNames: ["zot.ctf-system.svc.cluster.local"]`** と **`ipAddresses: ["10.10.20.20"]`** の両方を含めることで、`challenge-api`（Pod 内から DNS 名で Push）と Challenge Worker の `containerd`（ホスト OS から System Worker IP `10.10.20.20:5000` へ Pull）の双方が TLS 証明書検証を完全に通過できる。

### 4.2 Zot `config.json` & Helm `values.yaml`（TLS 必須 + Push/Pull RBAC 分離）

#### Zot ユーザー設計（`htpasswd`）

| ユーザー名 | 利用元 | 権限 | 備考 |
|---|---|---|---|
| `api-pusher` | `challenge-api` (`REGISTRY_PUSH_USERNAME`) | `challenges/**` に対する `read`, `create`, `update`, `delete` | `go-containerregistry` による tar 直接 Push 専用 |
| `node-puller` | Challenge Worker (`registries.yaml`) | `challenges/**` に対する `read` のみ | Push / Delete 不可。Digest 固定参照（`@sha256:...`）で Pull |
| （未認証 / その他） | — | `[]`（全拒否） | `defaultPolicy: []` / `anonymousPolicy: []` |

#### `htpasswd` Secret 作成コマンド例

```bash
# bcrypt (-B) で htpasswd を生成し ctf-system Namespace の Secret に登録
htpasswd -nbB api-pusher '<STRONG_API_PUSHER_PASSWORD>' > /tmp/zot-htpasswd
htpasswd -nbB node-puller '<STRONG_NODE_PULLER_PASSWORD>' >> /tmp/zot-htpasswd

kubectl -n ctf-system create secret generic zot-htpasswd \
  --from-file=htpasswd=/tmp/zot-htpasswd \
  --dry-run=client -o yaml | kubectl apply -f -
rm -f /tmp/zot-htpasswd
```

#### Zot `config.json`（完全版）

```json
{
  "distSpecVersion": "1.1.0",
  "storage": {
    "rootDirectory": "/var/lib/registry",
    "dedupe": true,
    "gc": true,
    "gcDelay": "24h",
    "gcInterval": "6h"
  },
  "http": {
    "address": "0.0.0.0",
    "port": "5000",
    "tls": {
      "cert": "/etc/zot/tls/tls.crt",
      "key": "/etc/zot/tls/tls.key"
    },
    "auth": {
      "htpasswd": {
        "path": "/etc/zot/auth/htpasswd"
      },
      "failDelay": 3
    },
    "accessControl": {
      "repositories": {
        "challenges/**": {
          "policies": [
            {
              "users": ["api-pusher"],
              "actions": ["read", "create", "update", "delete"]
            },
            {
              "users": ["node-puller"],
              "actions": ["read"]
            }
          ],
          "defaultPolicy": [],
          "anonymousPolicy": []
        },
        "**": {
          "defaultPolicy": [],
          "anonymousPolicy": []
        }
      },
      "adminPolicy": {
        "users": ["api-pusher"],
        "actions": ["read", "create", "update", "delete"]
      }
    }
  },
  "log": {
    "level": "info",
    "output": "/dev/stdout"
  },
  "extensions": {
    "search": { "enable": false },
    "ui": { "enable": false },
    "metrics": {
      "enable": true,
      "prometheus": {
        "path": "/metrics"
      }
    }
  }
}
```

> [!NOTE]
> **Zot のシンプル運用方針と `/v2/_catalog` について（`MED-15`）**:
> 標準構成ではプロキシサイドカーを置かず、Zot 単体の **TLS + `htpasswd` + `accessControl`（`api-pusher` と `node-puller` の Push/Pull 分離 + `defaultPolicy: []` / `anonymousPolicy: []` + UI/Search 無効化）**、**Digest 固定イメージ参照 (`@sha256:<digest>`)**、および **`cnp-zot-node-pull.yaml`（チャレンジ Pod から Zot `:5000` への接続遮断）** の組み合わせでシンプルに運用する。
> Zot の `accessControl` 仕様上、`challenges/**` の `read` を持つ `node-puller` 自体は `/v2/_catalog` や `/v2/*/tags/list` へアクセス可能だが、`node-puller` 認証情報は Challenge Worker VM の root のみが読める `/etc/rancher/k3s/registries.yaml` (`0600`) に閉じ込められている。万一 VM 侵害時の列挙まで厳格に遮断したい場合のみ、任意拡張として TLS 終端サイドカープロキシまたは Cilium Envoy L7 ポリシーを前段に追加する。

#### Zot Helm `values.yaml`（`k8s/platform/zot/values.yaml`）

```yaml
replicaCount: 1

image:
  repository: ghcr.io/project-zot/zot-linux-amd64
  tag: "v2.1.2"
  pullPolicy: IfNotPresent

# Tier 2 System Worker に固定配置
nodeSelector:
  ctf.io/pool: system

tolerations:
  - key: "ctf.io/pool"
    operator: "Equal"
    value: "system"
    effect: "NoSchedule"

service:
  type: ClusterIP
  port: 5000
  # System Worker VM 内部 IP で :5000 を待ち受け、Challenge Worker containerd から直接到達可能にする
  # (NodePort 30000-32767 帯域と一切衝突させない設計)
  externalIPs:
    - 10.10.20.20

persistence: true
pvc:
  create: true
  name: zot-storage
  accessMode: ReadWriteOnce
  storage: 40Gi
  storageClassName: local-path

mountConfig: true
configFiles:
  config.json: |-
    {
      "distSpecVersion": "1.1.0",
      "storage": {
        "rootDirectory": "/var/lib/registry",
        "dedupe": true,
        "gc": true,
        "gcDelay": "24h",
        "gcInterval": "6h"
      },
      "http": {
        "address": "0.0.0.0",
        "port": "5000",
        "tls": {
          "cert": "/etc/zot/tls/tls.crt",
          "key": "/etc/zot/tls/tls.key"
        },
        "auth": {
          "htpasswd": {
            "path": "/etc/zot/auth/htpasswd"
          },
          "failDelay": 3
        },
        "accessControl": {
          "repositories": {
            "challenges/**": {
              "policies": [
                {
                  "users": ["api-pusher"],
                  "actions": ["read", "create", "update", "delete"]
                },
                {
                  "users": ["node-puller"],
                  "actions": ["read"]
                }
              ],
              "defaultPolicy": [],
              "anonymousPolicy": []
            },
            "**": {
              "defaultPolicy": [],
              "anonymousPolicy": []
            }
          },
          "adminPolicy": {
            "users": ["api-pusher"],
            "actions": ["read", "create", "update", "delete"]
          }
        }
      },
      "log": {
        "level": "info"
      },
      "extensions": {
        "search": { "enable": false },
        "ui": { "enable": false },
        "metrics": {
          "enable": true,
          "prometheus": { "path": "/metrics" }
        }
      }
    }

extraVolumes:
  - name: zot-tls
    secret:
      secretName: zot-tls-secret
  - name: zot-htpasswd
    secret:
      secretName: zot-htpasswd

extraVolumeMounts:
  - name: zot-tls
    mountPath: /etc/zot/tls
    readOnly: true
  - name: zot-htpasswd
    mountPath: /etc/zot/auth
    readOnly: true

# TLS + htpasswd (anonymousPolicy: []) 有効時はチャート既定の HTTP /v2/ Probe が 400/401 となるため TCP :5000 Probe を明示
startupProbe:
  tcpSocket:
    port: 5000
  initialDelaySeconds: 5
  periodSeconds: 5
  failureThreshold: 12

livenessProbe:
  tcpSocket:
    port: 5000
  initialDelaySeconds: 15
  periodSeconds: 20

readinessProbe:
  tcpSocket:
    port: 5000
  initialDelaySeconds: 5
  periodSeconds: 10

podSecurityContext:
  runAsNonRoot: true
  runAsUser: 1000
  runAsGroup: 1000
  fsGroup: 1000

securityContext:
  allowPrivilegeEscalation: false
  readOnlyRootFilesystem: true
  capabilities:
    drop: ["ALL"]

resources:
  requests:
    cpu: "100m"
    memory: "128Mi"
  limits:
    cpu: "500m"
    memory: "512Mi"
```

> [!IMPORTANT]
> **Zot ヘルスチェック（`CRIT-02`）**: `project-zot/zot` Helm チャートの既定 `httpGet` Probe（平文 HTTP `/v2/`）は、TLS + `htpasswd`（`anonymousPolicy: []`）構成と衝突して `CrashLoopBackOff` を引き起こす。必ず上記のように `startupProbe` / `livenessProbe` / `readinessProbe` を `tcpSocket: { port: 5000 }` で上書きすること。

### 4.3 Challenge Worker `/etc/rancher/k3s/registries.yaml` 設定

Challenge Worker（`k3s-chall-01` / `k3s-chall-02`）上の `containerd` はホスト OS 側で稼働しているため、Pod 内 DNS 名 `zot.ctf-system.svc.cluster.local` をそのまま解決できない。そこで `registries.yaml` の `mirrors` 機能を使い、`zot.ctf-system.svc.cluster.local:5000` への Pull 要求を **System Worker の内部 IP (`https://10.10.20.20:5000`)** へ透過的に転送し、内部 Root CA で TLS 検証しつつ `node-puller` で Basic 認証を行う。

> [!IMPORTANT]
> **Cilium eBPF 環境でのノード Pull 許可（`CRIT-01`）**: `k8s/apps/base/networkpolicy.yaml` の標準 `NetworkPolicy` は Zot `:5000` への Pod 間 Ingress を `app: challenge-api` のみに制限しているため、`kubeProxyReplacement: true` の Cilium 環境では Challenge Worker ノードからの `externalIPs: [10.10.20.20]:5000` 接続がドロップされる。標準 `NetworkPolicy` で `0.0.0.0/0` を開くのではなく、**`k8s/platform/policies/cnp-zot-node-pull.yaml`**（`CiliumNetworkPolicy`）を適用し、`fromEntities: [host, remote-node]` と `ctf-system` の `app: challenge-api` からの TCP `:5000` のみを許可することで、チャレンジ Pod からの遮断を維持しつつノード `containerd` の Pull を通す。

1. まず内部 Root CA 証明書を各 Challenge Worker へ配布（パーミッション `0644`）:

```bash
# Control-Plane 側で CA 証明書をエクスポート
kubectl -n cert-manager get secret ctf-internal-root-ca-secret \
  -o jsonpath='{.data.ca\.crt}' | base64 -d > /tmp/ctf-internal-ca.crt

# 各 Challenge Worker に配置
sudo mkdir -p /etc/rancher/k3s/certs
sudo cp /tmp/ctf-internal-ca.crt /etc/rancher/k3s/certs/ctf-internal-ca.crt
sudo chmod 0644 /etc/rancher/k3s/certs/ctf-internal-ca.crt
```

2. `/etc/rancher/k3s/registries.yaml` を作成（パーミッション **`0600`**、root のみ読取可能）:

```yaml
# /etc/rancher/k3s/registries.yaml
mirrors:
  "zot.ctf-system.svc.cluster.local:5000":
    endpoint:
      - "https://10.10.20.20:5000"

configs:
  "10.10.20.20:5000":
    auth:
      username: "node-puller"
      password: "<STRONG_NODE_PULLER_PASSWORD>"
    tls:
      ca_file: "/etc/rancher/k3s/certs/ctf-internal-ca.crt"
      insecure_skip_verify: false
  "zot.ctf-system.svc.cluster.local:5000":
    auth:
      username: "node-puller"
      password: "<STRONG_NODE_PULLER_PASSWORD>"
    tls:
      ca_file: "/etc/rancher/k3s/certs/ctf-internal-ca.crt"
      insecure_skip_verify: false
```

```bash
sudo chmod 0600 /etc/rancher/k3s/registries.yaml
sudo systemctl restart k3s-agent
```

### 4.4 `challenge-api` 側（`go-containerregistry`）の TLS 認証設定

`challenge-api` Deployment には `cert-manager` が発行した `zot-tls-secret` から **`items: [{ key: ca.crt, path: ca.crt }]`** のみを `/etc/ctfbasis/ca/ca.crt` にマウントし（`tls.key` は絶対に露出させない）、認証情報は統合 Secret **`ctfbasis-secrets`** から注入する（実マニフェスト: `k8s/apps/base/challenge-api.yaml` および `k8s/apps/overlays/prod-proxmox/patch-prod-env.yaml`）：

```yaml
env:
  - name: REGISTRY_URL
    value: "zot.ctf-system.svc.cluster.local:5000"
  - name: REGISTRY_CA_CERT_FILE
    value: "/etc/ctfbasis/ca/ca.crt"
  - name: REGISTRY_INSECURE
    value: "false"
  - name: REGISTRY_PUSH_USERNAME
    valueFrom:
      secretKeyRef:
        name: ctfbasis-secrets
        key: REGISTRY_PUSH_USERNAME      # api-pusher
        optional: true
  - name: REGISTRY_PUSH_PASSWORD
    valueFrom:
      secretKeyRef:
        name: ctfbasis-secrets
        key: REGISTRY_PUSH_PASSWORD
        optional: true
volumeMounts:
  - name: zot-tls-ca
    mountPath: /etc/ctfbasis/ca
    readOnly: true
volumes:
  - name: zot-tls-ca
    secret:
      secretName: zot-tls-secret
      items:
        - key: ca.crt
          path: ca.crt
```

これにより、`challenge-api` が tar をアップロードすると `zot.ctf-system.svc.cluster.local:5000/challenges/<challengeID>:<shortComposeHash>` へ HTTPS Push され、返却された **`zot.ctf-system.svc.cluster.local:5000/challenges/<challengeID>@sha256:<digest>`** が DB に保存される。

---

## 5. サンドボックス・CNI・Admission・監視設定例

### 5.1 gVisor (`runsc`) containerd テンプレート & `RuntimeClass`

#### (1) Challenge Worker 上の gVisor ランタイム設定 (`/etc/containerd/runsc.toml`)

```toml
# /etc/containerd/runsc.toml
log_path = "/var/log/runsc/%ID%/shim.log"
log_level = "warning"

[runsc_config]
  # systrap は Nested Virtualization 不要かつ ptrace より高速・低オーバーヘッド
  platform = "systrap"
  # ネットワークは Cilium veth/host 経路と整合させる
  network = "sandbox"
  # gVisor 内の直接ホストパスアクセスを抑止
  directfs = "true"
```

#### (2) k3s containerd テンプレート (`/var/lib/rancher/k3s/agent/etc/containerd/config.toml.tmpl`)

> [!IMPORTANT]
> k3s は再起動時に `config.toml` を自動生成するため、`config.toml` を直接編集せず **`config.toml.tmpl`** を作成し `{{ template "base" . }}` を先頭に記述すること（これにより `registries.yaml` の自動反映が維持される）。
> また、**k3s v1.32+（containerd v2.x）** と **k3s v1.31 以前（containerd v1.7.x）** でプラグインキー名が異なるため、`k3s --version` および `/var/lib/rancher/k3s/agent/etc/containerd/config.toml` のヘッダ（`version = 3` か `version = 2` か）を確認して該当版を使うこと。

**containerd v2.x (`version = 3` / k3s v1.32+ 向け):**

```toml
{{ template "base" . }}

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"

[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runsc.options]
  TypeUrl = "io.containerd.runsc.v1.options"
  ConfigPath = "/etc/containerd/runsc.toml"
```

**containerd v1.7.x (`version = 2` / k3s v1.31 以前向け):**

```toml
{{ template "base" . }}

[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"

[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runsc.options]
  TypeUrl = "io.containerd.runsc.v1.options"
  ConfigPath = "/etc/containerd/runsc.toml"
```

#### (3) Kubernetes `RuntimeClass` マニフェスト (`k8s/platform/policies/runtimeclass.yaml`)

```yaml
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: gvisor
handler: runsc
scheduling:
  nodeSelector:
    ctf.io/pool: challenge
  tolerations:
    - key: "ctf.io/pool"
      operator: "Equal"
      value: "challenge"
      effect: "NoSchedule"
---
# 明示的に標準 runc を選択するチャレンジ向け（カーネル機能依存の特殊問など）
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: runc
handler: runc
scheduling:
  nodeSelector:
    ctf.io/pool: challenge
  tolerations:
    - key: "ctf.io/pool"
      operator: "Equal"
      value: "challenge"
      effect: "NoSchedule"
---
# 将来 Kata Containers (VM 隔離) を導入する場合の予約定義
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: kata
handler: kata-qemu
scheduling:
  nodeSelector:
    ctf.io/pool: challenge
  tolerations:
    - key: "ctf.io/pool"
      operator: "Equal"
      value: "challenge"
      effect: "NoSchedule"
```

### 5.2 Cilium Helm `values.yaml` & `CiliumClusterwideNetworkPolicy`

#### (1) Cilium Helm `values.yaml` (`k8s/platform/cilium/values.yaml`)

```yaml
# k3s の disable-kube-proxy と組み合わせて eBPF で kube-proxy を完全置換
kubeProxyReplacement: true
k8sServiceHost: "10.10.20.11"
k8sServicePort: 6443

routingMode: tunnel
tunnelProtocol: vxlan
tunnelPort: 8472

ipam:
  mode: kubernetes

# System Worker / Control-Plane / Challenge Worker 全ノードの Taint を許容して DaemonSet を配置
tolerations:
  - operator: Exists

operator:
  replicas: 1
  nodeSelector:
    ctf.io/pool: system
  tolerations:
    - key: "ctf.io/pool"
      operator: "Equal"
      value: "system"
      effect: "NoSchedule"

# Hubble による Pod 通信フローのリアルタイム可視化・監査
hubble:
  enabled: true
  metrics:
    enabled:
      - dns
      - drop
      - tcp
      - flow
      - icmp
      - httpV2:exemplars=true;labelsContext=source_ip,source_namespace,source_workload,destination_ip,destination_namespace,destination_workload,traffic_direction
  relay:
    enabled: true
    nodeSelector:
      ctf.io/pool: system
    tolerations:
      - key: "ctf.io/pool"
        operator: "Equal"
        value: "system"
        effect: "NoSchedule"
  ui:
    enabled: true
    nodeSelector:
      ctf.io/pool: system
    tolerations:
      - key: "ctf.io/pool"
        operator: "Equal"
        value: "system"
        effect: "NoSchedule"

prometheus:
  enabled: true
  serviceMonitor:
    enabled: false   # Phase 6 で kube-prometheus-stack 導入後に true へ変更
```

#### (2) `CiliumClusterwideNetworkPolicy` (`k8s/platform/policies/ccnp-challenge-isolation.yaml`)

個別の `inst-*` Namespace に設定漏れが起きても、すべての問題 Pod（`ctf-shared` および `inst-*` Namespace）から **部内 LAN (RFC1918)・クラウド/リンクローカルメタデータ (`169.254.0.0/16`)・kube-apiserver・Proxmox ホスト・CTFd** への外向き通信をクラスタ横断で遮断する。

```yaml
apiVersion: cilium.io/v2
kind: CiliumClusterwideNetworkPolicy
metadata:
  name: deny-challenge-egress-to-internal-and-lan
spec:
  description: "問題 Namespace (ctf-shared および ctf/type ラベル付き inst-*) の全 Pod から LAN・メタデータ・Control-Plane・ホスト網・DB/Registry への通信をクラスタ横断で遮断"
  endpointSelector:
    matchExpressions:
      - key: io.cilium.k8s.namespace.labels.ctf/type
        operator: In
        values:
          - shared
          - per-user-web
          - per-user-pwn
          - per-user-ssh
  egressDeny:
    # ノードホスト・他ノード・kube-apiserver への直接アクセスを遮断
    - toEntities:
        - host
        - remote-node
        - kube-apiserver
    # RFC1918 部内 LAN・リンクローカル/メタデータ (169.254.0.0/16) を遮断
    # ※Pod CIDR (10.42.0.0/16) と Service CIDR (10.43.0.0/16) のみ除外し、
    #   CoreDNS (:53) および SSH 用 challenge-api (:8080) は各 Namespace の NetworkPolicy で許可制御する
    - toCIDRSet:
        - cidr: 10.0.0.0/8
          except:
            - 10.42.0.0/16
            - 10.43.0.0/16
        - cidr: 172.16.0.0/12
        - cidr: 192.168.0.0/16
        - cidr: 169.254.0.0/16
        - cidr: fc00::/7
        - cidr: fe80::/10
    # 念のため ctf-system 内の postgres / redis / zot (registry) への直接 Egress も CCNP レベルで明示拒否
    - toEndpoints:
        - matchLabels:
            io.kubernetes.pod.namespace: ctf-system
            app: postgres
        - matchLabels:
            io.kubernetes.pod.namespace: ctf-system
            app: redis
        - matchLabels:
            io.kubernetes.pod.namespace: ctf-system
            app.kubernetes.io/name: zot
        - matchLabels:
            io.kubernetes.pod.namespace: ctf-system
            app: registry
```

> [!NOTE]
> `ctf-shared` および CTFbasis `k8s/driver.go` が動的生成する全 `inst-*` Namespace には `ctf/type` ラベル（`shared` / `per-user-web` / `per-user-pwn` / `per-user-ssh`）が付与されるため、上記単一の `CiliumClusterwideNetworkPolicy` で全チャレンジ Pod を漏れなく捕捉できる。また `10.0.0.0/8` から `10.42.0.0/16`・`10.43.0.0/16` のみを除外しているため、物理 LAN (`192.168.1.0/24`), CTF ノード網 (`10.10.20.0/24` — CTFd / Proxmox / Control-Plane / System Worker), メタデータ (`169.254.169.254`) はすべて即座に Drop される。

### 5.3 Kubernetes `ValidatingAdmissionPolicy` + Pod Security Admission + 最小権限 RBAC

#### (1) `ValidatingAdmissionPolicy` & `ValidatingAdmissionPolicyBinding` (`k8s/platform/policies/validating-admission-policy.yaml`)

Kubernetes v1.30+ 標準の CEL 式を用い、以下 3 系統のガードレールを kube-apiserver レベルで強制する：
1. **`restrict-challenge-api-scope`**: `system:serviceaccount:ctf-system:challenge-api` が作成・更新・削除できるリソースを `ctf-shared` / `inst-*` Namespace（および `inst-*` Namespace 自体）のみに制限し、`kube-system` や `ctf-system` の改ざんを防ぐ。
2. **`deny-privileged-challenge-pods`**: `ctf-shared` および `inst-*` Namespace 内で `privileged: true`、`hostNetwork`、`hostPID`、`hostIPC`、`hostPath` ボリューム、`automountServiceAccountToken != false`、`hostPort`、`procMount: Unmasked`、および危険な Capability（`ALL`, `SYS_ADMIN`, `NET_ADMIN`, `SYS_PTRACE`, `SYS_MODULE`, `DAC_READ_SEARCH` および `CAP_*` 表記）の追加を持つ Pod / Deployment 等を無条件に拒否する。
3. **`require-system-pool-selector`**: `ctf-system` Namespace 内の全 Pod に `spec.nodeSelector['ctf.io/pool'] == 'system'` を必須化し、運営系ワークロードが他ティアへフォールバック配置されることを防ぐ。

```yaml
# ポリシー1: challenge-api ServiceAccount の操作スコープを ctf-shared / inst-* に限定
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata:
  name: restrict-challenge-api-scope
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
      - apiGroups: [""]
        apiVersions: ["v1"]
        operations: ["CREATE", "UPDATE", "DELETE"]
        resources: ["namespaces"]
      - apiGroups: ["", "apps", "networking.k8s.io", "traefik.io"]
        apiVersions: ["*"]
        operations: ["CREATE", "UPDATE", "DELETE"]
        resources: ["pods", "deployments", "services", "networkpolicies", "ingressroutes"]
  matchConditions:
    - name: is-challenge-api-sa
      expression: "request.userInfo.username == 'system:serviceaccount:ctf-system:challenge-api'"
  validations:
    - expression: >
        request.resource.resource == 'namespaces'
          ? (request.operation == 'DELETE'
              ? oldObject.metadata.name.startsWith('inst-')
              : object.metadata.name.startsWith('inst-'))
          : (request.namespace == 'ctf-shared' || request.namespace.startsWith('inst-'))
      message: "challenge-api ServiceAccount may only manage inst-* namespaces and resources in ctf-shared or inst-* namespaces"
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata:
  name: restrict-challenge-api-scope-binding
spec:
  policyName: restrict-challenge-api-scope
  validationActions:
    - Deny
---
# ポリシー2: 問題 Namespace (ctf-shared / inst-*) 内の危険な Pod 設定を拒否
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
      - apiGroups: ["apps"]
        apiVersions: ["v1"]
        operations: ["CREATE", "UPDATE"]
        resources: ["deployments", "replicasets", "daemonsets", "statefulsets"]
  matchConditions:
    - name: is-challenge-namespace
      expression: "request.namespace == 'ctf-shared' || request.namespace.startsWith('inst-')"
  variables:
    - name: podSpec
      expression: "object.kind == 'Pod' ? object.spec : object.spec.template.spec"
    - name: allContainers
      expression: >
        variables.podSpec.containers
        + (has(variables.podSpec.initContainers) ? variables.podSpec.initContainers : [])
        + (has(variables.podSpec.ephemeralContainers) ? variables.podSpec.ephemeralContainers : [])
  validations:
    - expression: "!(has(variables.podSpec.hostNetwork) && variables.podSpec.hostNetwork)"
      message: "hostNetwork is forbidden in challenge namespaces"
    - expression: "!(has(variables.podSpec.hostPID) && variables.podSpec.hostPID)"
      message: "hostPID is forbidden in challenge namespaces"
    - expression: "!(has(variables.podSpec.hostIPC) && variables.podSpec.hostIPC)"
      message: "hostIPC is forbidden in challenge namespaces"
    - expression: >
        !has(variables.podSpec.volumes) ||
        variables.podSpec.volumes.all(v, !has(v.hostPath))
      message: "hostPath volumes are forbidden in challenge namespaces"
    - expression: >
        variables.allContainers.all(c,
          !(has(c.securityContext) && has(c.securityContext.privileged) && c.securityContext.privileged))
      message: "privileged containers are forbidden in challenge namespaces"
    - expression: >
        has(variables.podSpec.automountServiceAccountToken) &&
        variables.podSpec.automountServiceAccountToken == false
      message: "automountServiceAccountToken must be explicitly set to false in challenge namespaces"
    - expression: >
        variables.allContainers.all(c,
          !has(c.ports) || c.ports.all(p, !has(p.hostPort) || p.hostPort == 0))
      message: "hostPort is forbidden in challenge namespaces"
    - expression: >
        variables.allContainers.all(c,
          !(has(c.securityContext) && has(c.securityContext.procMount) && c.securityContext.procMount == 'Unmasked'))
      message: "procMount: Unmasked is forbidden in challenge namespaces"
    - expression: >
        variables.allContainers.all(c,
          !has(c.securityContext) ||
          !has(c.securityContext.capabilities) ||
          !has(c.securityContext.capabilities.add) ||
          c.securityContext.capabilities.add.all(cap,
            !(cap in ['ALL', 'SYS_ADMIN', 'NET_ADMIN', 'SYS_PTRACE', 'SYS_MODULE', 'DAC_READ_SEARCH', 'CAP_SYS_ADMIN', 'CAP_NET_ADMIN', 'CAP_SYS_PTRACE', 'CAP_SYS_MODULE', 'CAP_DAC_READ_SEARCH'])))
      message: "dangerous capabilities (SYS_ADMIN, NET_ADMIN, SYS_PTRACE, SYS_MODULE, DAC_READ_SEARCH, ALL) are forbidden in challenge namespaces"
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata:
  name: deny-privileged-challenge-pods-binding
spec:
  policyName: deny-privileged-challenge-pods
  validationActions:
    - Deny
---
# ポリシー3: ctf-system 内の全 Pod に ctf.io/pool=system nodeSelector を必須化
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata:
  name: require-system-pool-selector
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
      - apiGroups: [""]
        apiVersions: ["v1"]
        operations: ["CREATE", "UPDATE"]
        resources: ["pods"]
  matchConditions:
    - name: is-ctf-system-namespace
      expression: "request.namespace == 'ctf-system'"
  validations:
    - expression: "has(object.spec.nodeSelector) && 'ctf.io/pool' in object.spec.nodeSelector && object.spec.nodeSelector['ctf.io/pool'] == 'system'"
      message: "All Pods in ctf-system must explicitly set spec.nodeSelector['ctf.io/pool'] == 'system'"
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata:
  name: require-system-pool-selector-binding
spec:
  policyName: require-system-pool-selector
  validationActions:
    - Deny
```

#### (2) Pod Security Admission (PSA) 構成

`ctf-shared` Namespace（`k8s/apps/base/namespaces.yaml` および `driver.go:ensureNamespace` の双方）および `driver.go` が動的作成する全 `inst-*` Namespace には `pod-security.kubernetes.io/enforce: baseline` ラベルを付与する（`restricted` を全問題へ一律強制すると `ssh` / `boot2root` が root の `sshd` や `allowPrivilegeEscalation: true` を使えなくなるため、Namespace 共通は `baseline`、タイプ別の厳格プロファイルは `k8s/driver.go` + `ValidatingAdmissionPolicy` で強制する）。

```yaml
apiVersion: v1
kind: Namespace
metadata:
  name: ctf-shared
  labels:
    app.kubernetes.io/managed-by: CTFbasis
    ctf/type: shared
    pod-security.kubernetes.io/enforce: baseline
    pod-security.kubernetes.io/enforce-version: latest
    pod-security.kubernetes.io/warn: restricted
    pod-security.kubernetes.io/audit: restricted
```

#### (3) `challenge-api` 最小権限 RBAC (`k8s/apps/base/rbac.yaml`)

```yaml
apiVersion: v1
kind: ServiceAccount
metadata:
  name: challenge-api
  namespace: ctf-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: challenge-api-runtime
rules:
  - apiGroups: [""]
    resources: ["namespaces"]
    verbs: ["get", "list", "create", "delete"]
  - apiGroups: [""]
    resources: ["services"]
    verbs: ["get", "list", "create", "update", "patch", "delete"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list", "watch"]
  - apiGroups: ["apps"]
    resources: ["deployments"]
    verbs: ["get", "list", "create", "update", "patch", "delete"]
  - apiGroups: ["networking.k8s.io"]
    resources: ["networkpolicies"]
    verbs: ["get", "list", "create", "update", "patch", "delete"]
  - apiGroups: ["traefik.io"]
    resources: ["ingressroutes"]
    verbs: ["get", "list", "create", "update", "patch", "delete"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: challenge-api-runtime
subjects:
  - kind: ServiceAccount
    name: challenge-api
    namespace: ctf-system
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: challenge-api-runtime
```

### 5.4 監視・脅威検知構成（標準: 超軽量構成 ／ 任意オプション: Tetragon・Prometheus・Grafana・Loki）

> [!NOTE]
> **標準構成は超軽量運用（`metrics-server` + `/admin` + Cilium Hubble）**:
> CTFbasis の標準デプロイでは、オンプレミス Proxmox VM のメモリ消費を抑えるため **k3s 内蔵 `metrics-server`（`kubectl top`）・CTFbasis 管理画面 `/admin`（稼働インスタンス監視・強制破棄）・Cilium Hubble（通信 Drop 可視化）** の 3 点で運用する。
> 以下の **Tetragon / Prometheus / Grafana / Loki / Alloy は任意オプション（リポジトリ未配置の拡張テンプレート）** であり、RAM/ディスクに余裕がある大規模大会や長期監査ログ保全が必要な場合にのみ追加導入する。

#### (1) 【任意オプション】Tetragon Helm `values.yaml` テンプレート例（未配置）

```yaml
tetragon:
  enableProcessCred: true
  enableProcessNs: true
  prometheus:
    enabled: true
    port: 2112
  exportFilename: "/var/run/cilium/tetragon/tetragon.log"

# Challenge Worker 群を中心に全 Worker ノードで eBPF 監視
tolerations:
  - operator: Exists
```

#### (2) 【任意オプション】Tetragon `TracingPolicy` テンプレート例（ホスト脱出・不審バイナリ実行・機密ファイルアクセス検知）

`k8s/platform/tetragon/tracing-policy-escape-detect.yaml`:

```yaml
apiVersion: cilium.io/v1alpha1
kind: TracingPolicy
metadata:
  name: detect-challenge-escape-and-host-tampering
spec:
  kprobes:
    # 1. ホスト側機密ファイル（k3s registries.yaml / kubelet 設定 / shadow / docker.sock 等）の読み取り・改ざん検知
    - call: "security_file_open"
      syscall: false
      args:
        - index: 0
          type: "file"
      selectors:
        - matchArgs:
            - index: 0
              operator: "Prefix"
              values:
                - "/etc/rancher/k3s/"
                - "/var/lib/rancher/k3s/agent/"
                - "/etc/containerd/"
                - "/proc/1/root"
                - "/sys/fs/cgroup"
          matchActions:
            - action: Post

    # 2. コンテナ脱出・ネームスペース操作系システムコール (setns / unshare / mount / ptrace) の異常実行検知
    - call: "sys_setns"
      syscall: true
      args:
        - index: 0
          type: "int"
        - index: 1
          type: "int"
      selectors:
        - matchNamespaces:
            - namespace: Pid
              operator: NotIn
              values:
                - "host_ns"
          matchActions:
            - action: Post

    # 3. チャレンジコンテナ内での不審バイナリ・ネットワークツール・カーネルモジュール操作実行検知
    - call: "sys_execve"
      syscall: true
      args:
        - index: 0
          type: "string"
      selectors:
        - matchArgs:
            - index: 0
              operator: "Postfix"
              values:
                - "/insmod"
                - "/modprobe"
                - "/nsenter"
                - "/ctr"
                - "/crictl"
                - "/kubectl"
                - "/iptables"
                - "/nft"
                - "/bpftool"
          matchActions:
            - action: Post
```

> [!TIP]
> gVisor (`runsc`) 配下のプロセスが発行するシステムコールは gVisor ユーザー空間カーネル内で処理されるため、ホスト Linux カーネルで `sys_setns` や `/etc/rancher/k3s/` へのアクセスが Tetragon に検知された場合、それは **「gVisor の外側（ホスト側または `runc` コンテナ）で異常挙動が発生した」** 極めて高信頼な侵害アラート（High Severity）として即座に通知できる。

#### (3) 【任意オプション】Prometheus / Grafana / Loki / Alloy 監視構成テンプレート例（未配置）

すべての監視バックエンド（Prometheus, Grafana, Loki）は **Tier 2 System Worker (`ctf.io/pool=system`)** に固定配置し、ログ収集エージェント（**Grafana Alloy**）のみ DaemonSet として Challenge Worker にも展開する。これにより、**TTL 切れで自動削除された `inst-*` Pod のアクセスログ・クラッシュログ・Tetragon 検知ログを Loki に永続保全**できる。

| コンポーネント | 配置先 | 役割・保持期間 |
|---|---|---|
| **kube-prometheus-stack** (Prometheus + Alertmanager + Grafana) | `monitoring` NS (`ctf.io/pool=system`) | ノード CPU/RAM/Disk、Pod PID 使用率、Cilium Drop 数、Tetragon イベント数、Zot メトリクスを 15 日保持 |
| **Loki (SingleBinary モード)** | `monitoring` NS (`ctf.io/pool=system`) | 全 Pod ログ・`challenge-api` 監査ログ・Tetragon JSON ログを 30 日保持（TTL 削除後調査用） |
| **Grafana Alloy (DaemonSet)** | 全 Worker ノード | `/var/log/pods/` および `/var/run/cilium/tetragon/tetragon.log` を収集し System Worker 上の Loki へ Push |
| **Hubble UI** | `kube-system` NS (`ctf.io/pool=system`) | チャレンジ Pod の L3/L4/DNS Drop イベントをリアルタイム可視化（管理者ポートフォワードまたは Cloudflare Access 保護下で閲覧） |

`k8s/platform/monitoring/prometheus-values.yaml` 要点:

```yaml
defaultRules:
  create: true

prometheus:
  prometheusSpec:
    retention: 15d
    nodeSelector:
      ctf.io/pool: system
    tolerations:
      - key: "ctf.io/pool"
        operator: "Equal"
        value: "system"
        effect: "NoSchedule"
    storageSpec:
      volumeClaimTemplate:
        spec:
          storageClassName: local-path
          accessModes: ["ReadWriteOnce"]
          resources:
            requests:
              storage: 20Gi

grafana:
  adminPassword: "<CHANGE_ME_GRAFANA_PASSWORD>"
  nodeSelector:
    ctf.io/pool: system
  tolerations:
    - key: "ctf.io/pool"
      operator: "Equal"
      value: "system"
      effect: "NoSchedule"
  additionalDataSources:
    - name: Loki
      type: loki
      url: http://loki.monitoring.svc.cluster.local:3100
      access: proxy

alertmanager:
  alertmanagerSpec:
    nodeSelector:
      ctf.io/pool: system
    tolerations:
      - key: "ctf.io/pool"
        operator: "Equal"
        value: "system"
        effect: "NoSchedule"

prometheus-node-exporter:
  tolerations:
    - operator: Exists
```

---

## 6. IaC ディレクトリ構成・2段階 Helmfile・ArgoCD（任意オプション）

標準運用では省メモリ・シンプルさを優先し、基盤層（`k8s/platform/`）を **2 段階 `helmfile sync` + `kubectl apply -k`**、アプリ層（`k8s/apps/`）を **`kubectl apply -k`** の CLI 駆動で管理する。**ArgoCD は任意オプション** であり、導入する場合も **`k8s/apps/overlays/prod-proxmox`** と **`k8s/platform/policies/`** のみを GitOps 管理対象とし、初回ブートストラップ依存を持つ基盤 Helm チャート群とは責務を分離する。

### 6.1 実際のディレクトリ構成（リポジトリ同期済み）

```text
k8s/
├── platform/                              # クラスタ基盤アドオン（2段階 helmfile sync + policies）
│   ├── helmfile.yaml                      # stage=base (cilium/cert-manager/traefik) & stage=registry (zot)
│   ├── cilium/
│   │   └── values.yaml                    # eBPF kube-proxy replacement + Hubble UI
│   ├── cert-manager/
│   │   ├── values.yaml                    # cert-manager (System Worker 配置)
│   │   └── internal-ca.yaml               # 内部 Root CA ClusterIssuer + Zot 証明書
│   ├── traefik/
│   │   └── values.yaml                    # Traefik v3 (System Worker 固定、30000/32000 ポートなし)
│   ├── zot/
│   │   └── values.yaml                    # Zot OCI Registry (TLS + api-pusher/node-puller RBAC + TCP Probe)
│   ├── kube-system/
│   │   └── local-path-config.yaml         # 3層 Taint 環境向け local-path-provisioner helperPod 固定設定
│   └── policies/                          # ArgoCD 導入時の管理対象①
│       ├── kustomization.yaml             # ポリシー群の Kustomize エントリ
│       ├── runtimeclass.yaml              # gvisor / runc / kata RuntimeClass
│       ├── ccnp-challenge-isolation.yaml  # CiliumClusterwideNetworkPolicy
│       ├── cnp-zot-node-pull.yaml         # CiliumNetworkPolicy (ノード containerd → Zot :5000 Pull 許可)
│       └── validating-admission-policy.yaml # 3系統の ValidatingAdmissionPolicy + Binding
│   # ※ 任意オプション（標準では未配置）: tetragon/, monitoring/ (Prometheus/Grafana/Loki/Alloy)
│
└── apps/                                  # CTFbasis アプリ本体（Kustomize）
    ├── base/
    │   ├── kustomization.yaml
    │   ├── namespaces.yaml                # ctf-system, ctf-shared (PSA baseline ラベル付)
    │   ├── rbac.yaml                      # challenge-api ServiceAccount + 最小権限 ClusterRole
    │   ├── postgres.yaml                  # PostgreSQL 16 (ClusterIP, Recreate, seccomp/securityContext硬化)
    │   ├── redis.yaml                     # Redis 7 (--requirepass 対応, RateLimit / CTFd SSO nonce)
    │   ├── networkpolicy.yaml             # ctf-system / ctf-shared 隔離 NetworkPolicy
    │   ├── challenge-api.yaml             # Go/Echo API (非root 65532, COOKIE_SECURE/WEB_REQUIRE_NON_ROOT等)
    │   └── web.yaml                       # Next.js フロントエンド (非root 1001, /healthz Probe)
    └── overlays/
        ├── dev-k3d/                       # ローカル擬似 3 層 k3d 開発環境用 (scripts/dev-cluster.sh)
        │   ├── kustomization.yaml         # k3d-ctfbasis-reg:5000/ctfbasis/{api,web}:dev
        │   ├── patch-dev.yaml             # 127.0.0.1.nip.io, DEFAULT_RUNTIME_CLASS=none, COOKIE_SECURE=false等
        │   └── ingressroutes.yaml         # portal.127.0.0.1.nip.io / api.127.0.0.1.nip.io (dev隔離)
        └── prod-proxmox/                  # 本番 3 層 Proxmox k3s クラスタ用（ArgoCD 導入時の管理対象②）
            ├── kustomization.yaml         # イメージ固定タグ + base + cloudflared + ingressroutes
            ├── patch-system-placement.yaml # 全 ctf-system Pod を ctf.io/pool=system に固定
            ├── patch-prod-env.yaml        # Zot TLS CA マウント, ALLOW_SELF_REGISTER=false, gvisor等
            ├── cloudflared.yaml           # Cloudflare Tunnel (System Worker 固定, 非root)
            └── ingressroutes.yaml         # portal.example.org (/api 含む) / api.example.org IngressRoute
```

### 6.2 `k8s/platform/helmfile.yaml` と 2 段階ブートストラップ手順（`MED-14`）

`zot` は起動時に `zot-tls-secret`（`internal-ca.yaml` により `cert-manager` が発行）と `zot-htpasswd` Secret の両方を必要とするため、単発 `helmfile sync` では初回デプロイ時に依存循環で `ContainerCreating` となる。これを防ぐため、`k8s/platform/helmfile.yaml` では各リリースに **`labels: { stage: base | registry }`** を付与し、以下の **2 段階ブートストラップ** で適用する。

```bash
# Stage 1: 基盤（Cilium / cert-manager / Traefik）を導入
helmfile -f k8s/platform/helmfile.yaml -l stage=base sync

# Stage 1.5: 内部 Root CA & Zot TLS 証明書発行 + Zot htpasswd Secret 作成
kubectl create namespace ctf-system --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f k8s/platform/cert-manager/internal-ca.yaml
kubectl -n ctf-system wait --for=condition=Ready certificate/zot-tls-cert --timeout=120s
# (§4.2 の手順で zot-htpasswd Secret を ctf-system に作成)

# Stage 2: Zot OCI Registry を導入
helmfile -f k8s/platform/helmfile.yaml -l stage=registry sync
```

`k8s/platform/helmfile.yaml` 実体抜粋:

```yaml
repositories:
  - name: cilium
    url: https://helm.cilium.io/
  - name: jetstack
    url: https://charts.jetstack.io
  - name: traefik
    url: https://traefik.github.io/charts
  - name: project-zot
    url: https://zotregistry.dev/helm-charts

releases:
  - name: cilium
    namespace: kube-system
    labels:
      stage: base
    chart: cilium/cilium
    version: "1.16.5"
    values:
      - ./cilium/values.yaml

  - name: cert-manager
    namespace: cert-manager
    createNamespace: true
    labels:
      stage: base
    chart: jetstack/cert-manager
    version: "v1.16.2"
    needs:
      - kube-system/cilium
    values:
      - ./cert-manager/values.yaml

  - name: traefik
    namespace: kube-system
    labels:
      stage: base
    chart: traefik/traefik
    version: "33.2.1"
    needs:
      - kube-system/cilium
    values:
      - ./traefik/values.yaml

  - name: zot
    namespace: ctf-system
    createNamespace: true
    labels:
      stage: registry
    chart: project-zot/zot
    version: "0.1.68"
    needs:
      - cert-manager/cert-manager
    values:
      - ./zot/values.yaml

  # Optional add-ons (deferred): Tetragon eBPF runtime security, ArgoCD,
  # and extended observability stack (kube-prometheus-stack, loki, alloy).
```

### 6.3 【任意オプション】ArgoCD 導入時の構成（`prod-proxmox` + `policies/` のみ管理）

ArgoCD は必須ではないが、本番運用で GitOps 自動同期を行いたい場合は、`argocd` Namespace（`nodeSelector: {ctf.io/pool: system}` + `NoSchedule` Toleration）へ導入し、**管理範囲を `k8s/platform/policies/` と `k8s/apps/overlays/prod-proxmox` の 2 つに限定**する（CNI / cert-manager / Zot の初回ブートストラップは 2 段階 Helmfile に留めることで安全かつシンプルに保てる）：

1. **ArgoCD の導入**:
   ```bash
   kubectl create namespace argocd
   helm install argocd argo/argo-cd -n argocd \
     --set global.nodeSelector."ctf\.io/pool"=system \
     --set global.tolerations[0].key=ctf.io/pool \
     --set global.tolerations[0].operator=Equal \
     --set global.tolerations[0].value=system \
     --set global.tolerations[0].effect=NoSchedule
   ```
2. **秘密情報の分離（GitOps 対応）**:
   - `ctfbasis-secrets`・`cloudflared-token`・`zot-htpasswd` は Git へ直接置かず、事前作成済み Secret 参照（または Sealed Secrets / External Secrets Operator）を維持する。
3. **ArgoCD `Application` 定義例（既存マニフェストを無改修で参照）**:

```yaml
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: ctfbasis-policies
  namespace: argocd
  annotations:
    argocd.argoproj.io/sync-wave: "1"
spec:
  project: default
  source:
    repoURL: https://github.com/sunak-tech/CTFbasis.git
    targetRevision: main
    path: k8s/platform/policies
  destination:
    server: https://kubernetes.default.svc
  syncPolicy:
    automated:
      prune: true
      selfHeal: true
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: ctfbasis-apps-prod
  namespace: argocd
  annotations:
    argocd.argoproj.io/sync-wave: "2"
spec:
  project: default
  source:
    repoURL: https://github.com/sunak-tech/CTFbasis.git
    targetRevision: main
    path: k8s/apps/overlays/prod-proxmox
  destination:
    server: https://kubernetes.default.svc
    namespace: ctf-system
  syncPolicy:
    automated:
      prune: true
      selfHeal: true
```

---

## 7. Phase 1 〜 Phase 6 段階構築手順書（Runbook）& 検証チェックリスト

構築は必ず **Phase 1 → Phase 6 の順序** で進め、各 Phase 末尾の検証チェックリストをすべて合格してから次 Phase へ進むこと。

---

### Phase 1: Proxmox VM 作成 & Proxmox Firewall 適用

#### 作業手順
1. **Proxmox ブリッジ (`vmbr1`) 準備**:
   - Proxmox Web UI（または `/etc/network/interfaces`）で CTF 専用セグメント `10.10.20.0/24` 用のブリッジ/VLAN を用意し、ルーターまたは Proxmox ホスト側で `10.10.20.1` をゲートウェイとして構成する。
2. **VM 作成（§2.2 スペック表に従い 4〜5 台作成）**:
   - `ctfd-vm` (`10.10.20.10`), `k3s-cp-01` (`10.10.20.11`), `k3s-sys-01` (`10.10.20.20`), `k3s-chall-01` (`10.10.20.31`),（任意）`k3s-chall-02` (`10.10.20.32`)。
   - CPU タイプは `host`、ディスクは VirtIO SCSI + SSD emulation + Discard、NIC は VirtIO かつ **Firewall チェックボックス ON (`firewall=1`)** を必須とする。
3. **OS 初期設定（全 VM 共通）**:
   - Ubuntu 24.04 LTS インストール、SSH 公開鍵認証のみ許可（`PasswordAuthentication no`）、Swap 無効化（`sudo swapoff -a && sudo sed -i '/ swap / s/^/#/' /etc/fstab`）、時刻同期 (`chrony` / `systemd-timesyncd`) 有効化。
   - k3s Worker 用カーネルパラメータ設定（`/etc/sysctl.d/90-kubelet.conf`）:
     ```bash
     cat <<'EOF' | sudo tee /etc/sysctl.d/90-kubelet.conf
     vm.overcommit_memory = 1
     kernel.panic = 10
     kernel.panic_on_oops = 1
     fs.inotify.max_user_instances = 8192
     fs.inotify.max_user_watches = 524288
     EOF
     sudo sysctl --system
     ```
4. **Proxmox Firewall 適用**:
   - §3.1 の IPSet を Datacenter レベルで作成し、Datacenter Firewall を有効化する。
   - §3.2〜3.4 のルールを Host・各 VM に設定する。
   - **注意**: Phase 2〜4 のパッケージ取得（k3s / gVisor / apt）の間だけ、一時的に `k3s-chall-01` の `OUT ACCEPT TCP 443` ルールを有効化し、Phase 4 完了時に無効化（Disable）する。
5. **CTFd VM 構築**:
   - `ctfd-vm` に Docker / Docker Compose を導入し、CTFd + 専用 `cloudflared`（`ctf.example.org`）を起動。CTFbasis 向け SSO プラグインに共有シークレット（`CTFD_SSO_SECRET`）を設定する。

#### Phase 1 検証チェックリスト
- [ ] 管理端末から全 VM へ SSH 接続できる。
- [ ] `k3s-chall-01` から `curl -k --max-time 3 https://192.168.1.10:8006` が **タイムアウト（DROP）** する。
- [ ] `k3s-chall-01` から `nc -zv -w 3 10.10.20.10 8000`（CTFd）および `nc -zv -w 3 192.168.1.1 80`（部内 LAN）が **タイムアウト（DROP）** する。
- [ ] `k3s-chall-01` から `nc -zv -w 3 10.10.20.20 5432`（System Worker PostgreSQL ポート）が **タイムアウト（DROP）** する。

---

### Phase 2: 3層 k3s クラスタ構築 + Cilium (eBPF / Hubble) 導入

#### 作業手順
1. **Tier 1 Control-Plane (`k3s-cp-01`) 構築**:
   - `/etc/rancher/k3s/config.yaml` に §2.3 の Control-Plane 設定を配置（`local-storage` は System Worker 用に残す場合は `disable` から除外）。
   ```bash
   curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION="v1.31.4+k3s1" sh -s - server
   sudo cat /var/lib/rancher/k3s/server/node-token
   ```
2. **Tier 2 System Worker (`k3s-sys-01`) & Tier 3 Challenge Worker (`k3s-chall-01`) 参加**:
   - 取得したトークンを各 Worker の `/etc/rancher/k3s/node-token` (`chmod 600`) に配置し、§2.3 の `/etc/rancher/k3s/config.yaml` を配置してインストール：
   ```bash
   curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION="v1.31.4+k3s1" sh -s - agent
   ```
3. **基盤アドオン Stage 1（Cilium / cert-manager / Traefik）一括導入（2 段階 Helmfile の Stage 1）**:
   ```bash
   helmfile -f k8s/platform/helmfile.yaml -l stage=base sync
   ```
   （個別インストールする場合は `k8s/platform/cilium/values.yaml`・`cert-manager/values.yaml`・`traefik/values.yaml` を指定して `helm upgrade --install`）
4. **CoreDNS / `local-path-provisioner` の System Worker 固定**:
   - `k8s/platform/kube-system/local-path-config.yaml` を適用し、`local-path-provisioner` の動的 helper Pod も `ctf.io/pool=system` へ固定する：
     ```bash
     kubectl apply -f k8s/platform/kube-system/local-path-config.yaml
     ```
   - `local-path-provisioner` Deployment 自体にも `nodeSelector: {ctf.io/pool: system}` と `ctf.io/pool=system:NoSchedule` Toleration をパッチ適用し、Challenge Worker 上に基盤 Pod が載らないようにする（`coredns` は k3s 標準の control-plane Toleration で稼働）。

#### Phase 2 検証チェックリスト
- [ ] `kubectl get nodes -L ctf.io/pool` で `k3s-cp-01`, `k3s-sys-01` (`system`), `k3s-chall-01` (`challenge`) がすべて `Ready` になっている。
- [ ] `kubectl describe nodes | grep -E "Name:|Taints:"` で 3 層すべての `NoSchedule` Taint が設定されている。
- [ ] `cilium status --wait` が OK を返し、`KubeProxyReplacement: True` を表示する。
- [ ] `kubectl get pods -A -o wide` で `coredns` / `cilium-operator` / `hubble-ui` がすべて `k3s-sys-01` で稼働している。

---

### Phase 3: `cert-manager` 内部 Root CA + Zot OCI Registry (TLS + RBAC) + `registries.yaml` 構成

#### 作業手順
1. **Stage 1 (`stage=base`) の完了確認**:
   - Phase 2 で実行した `helmfile -f k8s/platform/helmfile.yaml -l stage=base sync` により `cilium`・`cert-manager`・`traefik` が `Ready` であることを確認する（未実行の場合はここで実行）。
2. **内部 Root CA & Zot TLS 証明書発行**:
   ```bash
   kubectl create namespace ctf-system --dry-run=client -o yaml | kubectl apply -f -
   kubectl apply -f k8s/platform/cert-manager/internal-ca.yaml
   kubectl -n ctf-system wait --for=condition=Ready certificate/zot-tls-cert --timeout=120s
   ```
3. **Zot `htpasswd` Secret 作成 & Stage 2 (`stage=registry`) デプロイ**:
   - §4.2 の手順で `zot-htpasswd` Secret を `ctf-system` Namespace に作成してから、2 段階 Helmfile の Stage 2 を実行する：
   ```bash
   helmfile -f k8s/platform/helmfile.yaml -l stage=registry sync
   ```
4. **内部 CA 証明書の配布と Challenge Worker `registries.yaml` 構成**:
   - §4.3 の手順で `/etc/rancher/k3s/certs/ctf-internal-ca.crt` と `/etc/rancher/k3s/registries.yaml` (`chmod 600`) を全 Challenge Worker に配置し、`sudo systemctl restart k3s-agent` を実行する。
   - `challenge-api` 側は Step 2 で発行済みの `zot-tls-secret` から `items: [{ key: ca.crt, path: ca.crt }]` のみを `/etc/ctfbasis/ca/ca.crt` にマウントする設計（`prod-proxmox/patch-prod-env.yaml`）のため、別途 CA 専用 Secret を作成する必要はない（`tls.key` はマウントされない）。

#### Phase 3 検証チェックリスト
- [ ] `k3s-chall-01` から CA 証明書指定で `curl --cacert /etc/rancher/k3s/certs/ctf-internal-ca.crt -u node-puller:<PASS> https://10.10.20.20:5000/v2/` が `200 OK` を返す。
- [ ] 認証なしでの `curl --cacert ... https://10.10.20.20:5000/v2/` が `401 Unauthorized` になる。
- [ ] `node-puller` で `POST https://10.10.20.20:5000/v2/challenges/test/blobs/uploads/`（Push 試行）を実行し、`403 Forbidden`（または `401`）で拒否される。
- [ ] `api-pusher` でテストイメージを Push し、Digest 参照で `k3s-chall-01` の `crictl pull zot.ctf-system.svc.cluster.local:5000/challenges/smoke@sha256:<digest>` が成功する（Phase 4 の `cnp-zot-node-pull.yaml` 適用後も維持されること）。

---

### Phase 4: gVisor (`runsc`) RuntimeClass + `ValidatingAdmissionPolicy` + `CiliumClusterwideNetworkPolicy` 適用

#### 作業手順
1. **Challenge Worker へ gVisor (`runsc` + `containerd-shim-runsc-v1`) をインストール**:
   ```bash
   # 各 Challenge Worker (k3s-chall-01, k3s-chall-02) で実行
   ARCH=$(uname -m)
   URL="https://storage.googleapis.com/gvisor/releases/release/latest/${ARCH}"
   wget -q "${URL}/runsc" "${URL}/runsc.sha512" \
        "${URL}/containerd-shim-runsc-v1" "${URL}/containerd-shim-runsc-v1.sha512"
   sha512sum -c runsc.sha512 -c containerd-shim-runsc-v1.sha512
   rm -f *.sha512
   chmod a+rx runsc containerd-shim-runsc-v1
   sudo mv runsc containerd-shim-runsc-v1 /usr/local/bin/
   ```
2. **containerd テンプレート設定 & 再起動**:
   - §5.1 の `/etc/containerd/runsc.toml` と `/var/lib/rancher/k3s/agent/etc/containerd/config.toml.tmpl` を配置し、`sudo systemctl restart k3s-agent` を実行する。
   - **Proxmox Firewall 締め直し**: パッケージ取得完了後、`k3s-chall-*` の一時的な `OUT ACCEPT TCP 443` ルールを **無効化** する。
3. **`RuntimeClass` / `CiliumClusterwideNetworkPolicy` / Zot `CiliumNetworkPolicy` / `ValidatingAdmissionPolicy` 適用**:
   ```bash
   kubectl apply -k k8s/platform/policies
   ```
   （`runtimeclass.yaml`, `ccnp-challenge-isolation.yaml`, `cnp-zot-node-pull.yaml`, `validating-admission-policy.yaml` が一括適用される）

#### Phase 4 検証チェックリスト
- [ ] `gvisor` RuntimeClass 指定のテスト Pod を `ctf-shared` で起動し、`kubectl -n ctf-shared exec <pod> -- dmesg` で **`Starting gVisor...`** が出力され、`uname -r` がホストカーネルと異なる（gVisor 仮想カーネル）ことを確認。
- [ ] `ctf-shared` に `privileged: true`・`hostPath`・`hostPort`・`procMount: Unmasked`・危険 Capability（`SYS_ADMIN` 等）を含む Pod を `kubectl apply` し、`ValidatingAdmissionPolicy`（`deny-privileged-challenge-pods`）により **Admission 拒否** されることを確認。
- [ ] `ctf-system` に `nodeSelector: {ctf.io/pool: system}` のない Pod を作成試行し、`require-system-pool-selector` により **拒否** されることを確認。
- [ ] `challenge-api` ServiceAccount 権限（`--as=system:serviceaccount:ctf-system:challenge-api`）で `kube-system` への Deployment 作成を試行し、`restrict-challenge-api-scope` により **拒否** されることを確認。
- [ ] `ctf-shared` のテスト Pod から Proxmox (`192.168.1.10:8006`), 部内 LAN, `169.254.169.254`, `postgres.ctf-system:5432`, `zot.ctf-system:5000` への接続がすべてタイムアウト/拒否されることを確認。

---

### Phase 5: CTFbasis (`challenge-api`, `web`, `postgres`, `redis`) + Cloudflare Tunnel + Traefik デプロイ & E2E セキュリティ検証

#### 作業手順
1. **Traefik v3 デプロイ確認（System Worker 固定）**:
   - Phase 2 の `helmfile -f k8s/platform/helmfile.yaml -l stage=base sync` で `k8s/platform/traefik/values.yaml`（`ctf.io/pool=system` 固定・不要な `30000`/`32000` エントリポイントなし）が稼働していることを確認する。
2. **本番 Secret の作成（Git 管理外・手動または外部 Secret 管理）**:
   - `ctf-system` Namespace に以下の 2 つの Secret を登録する：
     - **`ctfbasis-secrets`**（9 キー）: `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `REDIS_PASSWORD`（設定すると `redis` が自動で `--requirepass` 認証を有効化）, `JWT_SECRET`（32 バイト以上・64 文字以上ランダム推奨）, `INTERNAL_API_TOKEN`（32 バイト以上・64 文字以上ランダム推奨）, `REGISTRY_PUSH_USERNAME` (`api-pusher`), `REGISTRY_PUSH_PASSWORD`, `CTFD_SSO_SECRET`（[ctfd-sso-contract.md](ctfd-sso-contract.md) 参照）
     - **`cloudflared-token`**（1 キー）: `TUNNEL_TOKEN`（Cloudflare Zero Trust Tunnel トークン）
3. **CTFbasis アプリケーション本体 & NetworkPolicy デプロイ**:
   ```bash
   kubectl apply -k k8s/apps/overlays/prod-proxmox
   # DB マイグレーション適用確認（00001 〜 00003_security_hardening.sql）
   kubectl -n ctf-system rollout status deploy/postgres deploy/redis deploy/challenge-api deploy/web deploy/cloudflared
   ```
4. **ルーターのポートフォワード設定 & Cloudflare DNS 設定**:
   - ルーターで `TCP 30000-32767` → `10.10.20.31`（`k3s-chall-01`）のポート転送を有効化。
   - Cloudflare DNS で `portal.example.org`, `api.example.org`, `*.challs-xxx.com` を Tunnel CNAME へ、`play.challs-xxx.com` を A レコード（DNS Only）へ設定。

#### Phase 5 E2E セキュリティ検証チェックリスト（本番公開前必須ゲート）
- [ ] **認可・自己登録テスト**:
  - `ALLOW_SELF_REGISTER=false` の状態で `POST /api/auth/register` が `403 Forbidden` になる。
  - `player` ロール JWT で `POST /api/challenges`・`PATCH`・`DELETE`・`publish`・`artifact` がすべて `403 Forbidden` になる。
  - `MAX_ARTIFACT_MB` 超過の tar アップロードが `413 Request Entity Too Large` で拒否される。
- [ ] **脱 `docker.sock` & Digest 固定テスト**:
  - `author` ロールで tar をアップロードし、`challenges.image` に `zot.ctf-system.svc.cluster.local:5000/challenges/<id>@sha256:<64hex>` が保存される。
  - 同一問題の修正版 tar を再アップロードした際、異なる Digest が記録され、新規インスタンスで最新イメージが確実に起動する。
- [ ] **全 5 タイプ起動・隔離テスト**:
  - `web_shared`: `https://web-<id>.challs-xxx.com` で応答し、`portal.example.org` と別ドメインであることを確認。
  - `web_private`: `inst-<id>` Namespace と `https://inst-<id>.challs-xxx.com` が生成され、破棄時に Namespace ごと削除されることを確認。
  - `pwn`: `nc play.challs-xxx.com <30xxx>` で接続可能。シェル上で `id` が `uid=1000(ctf)`、`touch /test` が `Read-only file system`、`/tmp` のみ書込可、フォークボム試行が `pod-max-pids=256` で抑止され他 Pod やノードに影響しないことを確認。
  - `ssh` / `boot2root`: `ssh ctf@play.challs-xxx.com -p <32xxx>` で動的パスワードログイン成功。初回 `GET /api/instances/:id` 以降はパスワードが `NULL` 化されることを確認。
- [ ] **横展開・内部コールバック攻撃シミュレーション**:
  - SSH コンテナ内から `curl -k https://zot.ctf-system.svc.cluster.local:5000/v2/` および `nc -zv postgres.ctf-system.svc.cluster.local 5432` が **完全に遮断** される。
  - SSH コンテナ内から読み取った `INTERNAL_API_TOKEN` を使い、別ユーザーの `instanceB` に対して `POST http://challenge-api.ctf-system.svc.cluster.local:8080/internal/instances/<instanceB>/credentials` を叩いた際、`401 Unauthorized` で拒否される。
  - コンテナ内に `/var/run/secrets/kubernetes.io/serviceaccount` がマウントされていない（`automountServiceAccountToken: false`）。
- [ ] **TTL クリーンアップ & 滞留リカバリテスト**:
  - TTL 超過後に Cleanup Worker が `inst-*` Namespace と NodePort を自動回収することを確認。

---

### Phase 6: 【任意オプション】Prometheus / Grafana / Loki / Alloy / Tetragon 拡張監視・検知導入と運用・ロールバック手順

> [!NOTE]
> **本 Phase は任意オプション**である。標準の本番構成では Phase 5 までで完結し、**k3s 内蔵 `metrics-server` + CTFbasis `/admin` 管理画面 + Cilium Hubble** による超軽量監視で運用する。以下の拡張スタック（マニフェストは §5.4 のテンプレートから作成）は、長期ログ保全やホスト eBPF 異常検知が追加で必要な場合にのみ導入すること。

#### 作業手順
1. **Tetragon 導入 & 脱出検知ポリシー適用**:
   ```bash
   helm upgrade --install tetragon cilium/tetragon \
     --namespace kube-system --version 1.3.0 \
     -f k8s/platform/tetragon/values.yaml
   kubectl apply -f k8s/platform/tetragon/tracing-policy-escape-detect.yaml
   ```
2. **Prometheus / Grafana / Loki / Alloy 導入**:
   ```bash
   helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
   helm repo add grafana https://grafana.github.io/helm-charts
   helm repo update

   helm upgrade --install kube-prometheus-stack prometheus-community/kube-prometheus-stack \
     --namespace monitoring --create-namespace --version 67.4.0 \
     -f k8s/platform/monitoring/prometheus-values.yaml

   helm upgrade --install loki grafana/loki \
     --namespace monitoring --version 6.24.0 \
     -f k8s/platform/monitoring/loki-values.yaml

   helm upgrade --install alloy grafana/alloy \
     --namespace monitoring --version 0.10.1 \
     -f k8s/platform/monitoring/alloy-values.yaml
   ```
3. **Cilium ServiceMonitor 有効化**:
   - `k8s/platform/cilium/values.yaml` の `prometheus.serviceMonitor.enabled: true` に更新して `helm upgrade` を実行。
4. **必須アラートルール設定（Alertmanager → Discord / Slack Webhook）**:
   - `TetragonPolicyEvent` > 0（脱出・機密ファイルアクセス検知 — **Critical**）
   - `CiliumDropCount` 急増（スキャン・横展開試行 — **Warning**）
   - Challenge Worker の CPU > 85% / RAM > 85% / Disk > 80% / PIDs > 70%（DoS 予兆 — **Warning/Critical**）
   - `challenge-api` 5xx エラー率上昇・`terminating` インスタンス滞留継続（**Warning**）

#### Phase 6 検証チェックリスト
- [ ] Grafana で全ノードメトリクス、Cilium Drop 数、Loki の `inst-*` Pod ログが表示される。
- [ ] テスト用の `inst-*` Pod を削除した後も、Loki 上で当該 Pod のログが検索・閲覧できる。
- [ ] Challenge Worker ホスト上で `sudo cat /etc/rancher/k3s/registries.yaml` をテスト実行した際、Tetragon ログ (`kubectl -n kube-system logs ds/tetragon -c export-stdout`) と Loki にイベントが記録される。
- [ ] Hubble UI（`kubectl -n kube-system port-forward svc/hubble-ui 12000:80`）で `ctf-shared` / `inst-*` の通信フローと Drop パケットが可視化される。

#### 運用・インシデント対応 & ロールバック手順

| 事象 | 即時対応（封じ込め） | ロールバック / 復旧手順 |
|---|---|---|
| **Tetragon で脱出検知 / Challenge Worker 侵害疑い** | 1. Proxmox UI で該当 Challenge Worker VM のネットワークリンクを切断または VM 停止（`qm stop`）<br/>2. 事前に Proxmox スナップショット / メモリダンプを取得（フォレンジック保全） | 1. クリーンなゴールデンイメージ（スナップショット）から Challenge Worker VM を再作成<br/>2. `node-puller` パスワードと `k3s` ノードトークンをローテーション<br/>3. 原因となった問題を `POST /api/challenges/:id/unpublish` で即時非公開化 |
| **特定問題で gVisor 互換性エラーが発生** | 該当問題の `PATCH /api/challenges/:id` で `runtime_class` を一時的に `runc` へ変更（全体 `DEFAULT_RUNTIME_CLASS=gvisor` は維持） | 問題のベースイメージまたはシステムコール利用箇所を修正後、`runtime_class` を `""`（既定 `gvisor`）へ戻す |
| **`challenge-api` / DB マイグレーション障害** | `kubectl -n ctf-system rollout undo deploy/challenge-api` で直前リビジョンへ即座に切り戻し | DB スキーマ戻しが必要な場合は `00003_security_hardening.sql` の `+goose Down`（`terminating_at`, `runtime_class` 削除）を実行前に `pg_dump` バックアップを取得した上で適用 |
| **Proxmox Firewall 誤設定による管理通信断** | Proxmox ホストのコンソール（Web VNC / 物理端末）から `pve-firewall stop` で一時解除し、ルール修正後に `pve-firewall start` | `/etc/pve/firewall/*.fw` の事前バックアップからリストア |

---

## 8. 付録: ローカル `dev-k3d` 互換設定 & 環境変数リファレンス

### 8.1 ローカル `dev-k3d`（擬似 3 層クラスタ）互換設定

開発者の PC 上では `scripts/dev-cluster.sh` により **擬似 3 層 `k3d` クラスタ**（`server-0`: Control-Plane、`agent-0`: `ctf.io/pool=system`、`agent-1`: `ctf.io/pool=challenge:NoSchedule`、ローカルレジストリ `k3d-ctfbasis-reg:5000`）を作成し、本番と同一のバイナリ・ベースマニフェストに対して `k8s/apps/overlays/dev-k3d/patch-dev.yaml` + `ingressroutes.yaml` を適用するだけで動作する（手順詳細は [local-k3d-verification.md](local-k3d-verification.md) を参照）：

```dotenv
# ローカル dev-k3d (擬似 3 層) 互換設定（k8s/apps/overlays/dev-k3d/patch-dev.yaml と同期）
DEBUG=true
COOKIE_SECURE=false                 # ローカル HTTP (nip.io:8080) で HttpOnly Cookie を送受信可能にする
BASE_DOMAIN=127.0.0.1.nip.io
CONNECT_HOST=127.0.0.1
REGISTRY_URL=k3d-ctfbasis-reg:5000
REGISTRY_INSECURE=true              # ローカル HTTP Registry への Push を許可
DEFAULT_RUNTIME_CLASS=none          # RuntimeClassName フィールドを省略し標準 runc で起動
CHALLENGE_NODE_POOL=challenge       # 擬似 3 層 k3d の agent-1 へ隔離（単体 go run 時のみ空文字）
ALLOW_SELF_REGISTER=true            # 開発・テスト時の /api/auth/register を有効化
```

> [!WARNING]
> 本番環境（`overlays/prod-proxmox`）では、必ず本番セキュア値（`DEBUG=false`, `COOKIE_SECURE=true`, `DEFAULT_RUNTIME_CLASS=gvisor`, `CHALLENGE_NODE_POOL=challenge`, `REGISTRY_INSECURE=false`, `ALLOW_SELF_REGISTER=false`）を使用する。

### 8.2 バックエンド環境変数リファレンス（本番 Proxmox vs ローカル `dev-k3d`）

| 環境変数 | デフォルト値 (`config.go`) | 本番 Proxmox (`prod-proxmox`) 推奨値 | ローカル (`dev-k3d`) 推奨値 | 説明 |
|---|---|---|---|---|
| `REGISTRY_URL` | `zot.ctf-system.svc.cluster.local:5000` | `zot.ctf-system.svc.cluster.local:5000` | `k3d-ctfbasis-reg:5000` | OCI Registry 接続先。DB には `<REGISTRY_URL>/challenges/<challengeID>@sha256:<digest>` を保存 |
| `REGISTRY_CA_CERT_FILE` | `""` | `/etc/ctfbasis/ca/ca.crt` | `""` | `zot-tls-secret` (`items: [ca.crt]`) をマウントした内部 Root CA 証明書 PEM パス（TLS 検証用） |
| `REGISTRY_PUSH_USERNAME` | `""` | `api-pusher` | `""` | Zot Push 用 Basic 認証ユーザー名（Secret から注入） |
| `REGISTRY_PUSH_PASSWORD` | `""` | `<STRONG_API_PUSHER_PASSWORD>` | `""` | Zot Push 用 Basic 認証パスワード（Secret から注入） |
| `REGISTRY_INSECURE` | `false` | **`false`** | `true` | `true` の場合のみ HTTP レジストリ接続を許可 |
| `DEFAULT_RUNTIME_CLASS` | `gvisor` | **`gvisor`** | `none` | 問題未指定時の `RuntimeClassName`（`gvisor` / `runc` / `kata` / `none`） |
| `CHALLENGE_NODE_POOL` | `""` | **`challenge`** | `challenge` | 設定時 `ctf.io/pool=<値>` の `nodeSelector` と `NoSchedule` Toleration を付与（単体ローカル検証時のみ空） |
| `WEB_REQUIRE_NON_ROOT` | `false` | `false`（厳格な公開大会は **`true`**） | `false` | `true` で `web_shared` / `web_private` に `runAsNonRoot: true` を強制（詳細は [challenge-authoring-guide.md](challenge-authoring-guide.md)） |
| `ALLOW_SELF_REGISTER` | `true` | **`false`**（CTFd SSO のみ） | `true` | `false` の場合 `POST /api/auth/register` を `403 Forbidden` で拒否（UI は `GET /api/auth/config` で自動出し分け） |
| `COOKIE_SECURE` | `!DEBUG`（未設定時） | **`true`** | `false` | `ctfbasis_refresh_token` HttpOnly Cookie（`SameSite=Lax`, `Path=/api/auth`）の `Secure` 属性 |
| `REDIS_URL` | `redis://localhost:6379` | `redis://redis.ctf-system.svc.cluster.local:6379` | `redis://redis.ctf-system.svc.cluster.local:6379` | レート制限および CTFd SSO `nonce` リプレイ防止用 Redis 接続先 |
| `REDIS_PASSWORD` | `""` | `<STRONG_REDIS_PASSWORD>`（Secret） | 任意（`ctfbasis-secrets`） | 設定時 `redis` Pod は `--requirepass` 認証を有効化し、API 側も認証接続する |
| `CTFD_SSO_SECRET` | `""` | `<64+文字ランダム秘密鍵>` | 任意（未設定時 SSO 503） | CTFd SSO HMAC-SHA256 共有シークレット（詳細は [ctfd-sso-contract.md](ctfd-sso-contract.md)） |
| `CTFD_SSO_MAX_SKEW_SECONDS` | `120` | `120` | `120` | SSO タイムスタンプ許容幅（秒）。Redis `nonce` TTL は `2 * maxSkew + 60` 秒（既定 `300` 秒） |
| `MAX_ARTIFACT_MB` | `512` | `512`（必要に応じ調整） | `512` | Artifact tar アップロード上限（超過時 `413 Request Entity Too Large`） |
| `MAX_INSTANCES_PER_USER` | `3` | `3` | `3` | ユーザー 1 人あたりの最大同時稼働インスタンス数 |
| `MAX_TOTAL_INSTANCES` | `100` | `100`（クラスタ容量に応じ調整） | `100` | クラスタ全体の最大同時稼働インスタンス数（`0` で無制限） |
| `RATE_LIMIT_AUTH_PER_MIN` / `SPAWN_PER_MIN` | `20` / `10` | `20` / `10` | `20` / `10` | 認証系 / インスタンス起動系の Redis レート制限（回/分、`0` で無効） |
| `BASE_DOMAIN` | `challs.example.com` | `challs-xxx.com`（運営と別ドメイン） | `127.0.0.1.nip.io` | Web 問題 (`web-<id>` / `inst-<id>`) の公開用親ドメイン |
| `CONNECT_HOST` | (`BASE_DOMAIN` にフォールバック) | `play.challs-xxx.com` (DNS Only) | `127.0.0.1` | Pwn (`nc`) / SSH の直接 TCP 接続先ホスト名・IP |
| `INTERNAL_API_TOKEN` | `changeme`（※`DEBUG=false` 時 32B 未満・`changeme*` 起動拒否） | `<64+文字ランダム秘密鍵>` | `localdev_master_secret_change_me` | SSH / Boot2Root 向けインスタンス別 HMAC-SHA256 (`ctfbasis-instance-v1:<instanceID>`) 派生用マスター鍵 |
| `INTERNAL_API_BASE_URL` | `http://challenge-api.ctf-system.svc.cluster.local:8080` | `http://challenge-api.ctf-system.svc.cluster.local:8080` | `http://challenge-api.ctf-system.svc.cluster.local:8080` | SSH / Boot2Root コンテナからの資格情報コールバック先 URL |
| `TCP_PORT_RANGE_START` / `END` | `30000` / `31000` | `30000` / `31000` | `30000` / `30009` | Pwn インスタンス用動的 NodePort 範囲 |
| `SSH_PORT_RANGE_START` / `END` | `32000` / `32767` | `32000` / `32767` | `32000` / `32009` | SSH / Boot2Root インスタンス用動的 NodePort 範囲 |
| `INGRESS_ENTRYPOINT` | `web` | **`web`** | `web` | Traefik `IngressRoute` の `entryPoints` 名（`cloudflared` → Traefik `:80` 転送と整合） |
| `INGRESS_TLS_ENABLED` | `false` | **`false`** | `false` | `IngressRoute` に `tls: {}` を付与するか（Cloudflare Edge TLS 終端時は `false`） |
| `INGRESS_URL_SCHEME` | `https` | **`https`** | `http` | API がクライアントへ返す Web チャレンジ URL のスキーム |
| `INGRESS_PUBLIC_PORT` | `0`（省略） | `0`（省略） | `8080` | 非標準ポート公開時（`dev-k3d` `:8080` 等）に Web チャレンジ URL へ付与するポート番号 |
| `NODEPORT_EXTERNAL_TRAFFIC_POLICY` | `Local` | **`Local`**（複数 Worker かつ LB なし時は `Cluster`） | `Local` | `pwn`/`ssh`/`boot2root` の NodePort Service `externalTrafficPolicy` |
