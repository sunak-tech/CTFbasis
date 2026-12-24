# Proxmox VE 本番セキュアインフラ設計・構築手順

3 層 k3s クラスタ + 独立 CTFd VM による本番構成の設計と構築 Runbook。  
K8s マニフェスト本体は [k8s/platform/](../k8s/platform/) と [k8s/apps/](../k8s/apps/) に配置済みのため、本書ではホスト側設定・FW ルール・構築手順・環境変数に絞って記載する。

---

## 1. 全体構成と 5 層防御

```
Internet ─▶ Cloudflare Tunnel (HTTPS) ─▶ k3s-sys-01 (Traefik :80 / Web UI / API / *.challs-xxx.com)
         ─▶ Cloudflare Tunnel (HTTPS) ─▶ ctfd-vm (CTFd + ctfbasis_sso プラグイン)
         ─▶ Router PF (TCP 30000-31000, 32000-32767) ─▶ k3s-chall-01 (Pwn / SSH NodePort)
```

| 層 | 実装 | 防御対象 |
|---|---|---|
| L1 ハイパーバイザ FW | Proxmox Firewall (`firewall=1`, Challenge VM は `IN/OUT: DROP`) | VM 脱出後の Proxmox 管理画面・LAN・CTFd・DB への到達 |
| L2 ノード物理分離 | 3 層 VM + `NoSchedule` Taint + `ctf.io/pool` ラベル | 基盤 Pod (`ctf-system`) と問題 Pod (`ctf-shared`/`inst-*`) の同居防止 |
| L3 ランタイム隔離 | gVisor (`runsc` / `systrap`) + `pod-max-pids=256` | カーネル脆弱性・フォークボム |
| L4 Admission / RBAC | `ValidatingAdmissionPolicy` + PSA (`restricted`/`baseline`) + 最小 RBAC | 特権コンテナ・`hostPath`・`challenge-api` スコープ逸脱 |
| L5 ネットワーク / 認証 | Cilium eBPF (`CCNP`/`CNP`) + Zot TLS/RBAC + 運営/問題ドメイン分離 | Pod 間横展開・Zot 不正 Push・Cookie 汚染・認証リプレイ |

---

## 2. ネットワーク・VM・k3s ノード設計

### 2.1 リファレンスネットワーク

| セグメント | CIDR / IP | Bridge | 備考 |
|---|---|---|---|
| 保護対象 LAN / Proxmox 管理 | `192.168.1.0/24` (`192.168.1.10`) | `vmbr0` | Challenge VM から到達禁止 |
| CTF 専用網 | `10.10.20.0/24` (GW `10.10.20.1`) | `vmbr1` | 全 VM で Proxmox FW 有効 |
| Pod / Service CIDR | `10.42.0.0/16` / `10.43.0.0/16` | Cilium VXLAN (`UDP 8472`) | CoreDNS: `10.43.0.10` |

### 2.2 VM スペック（Ubuntu 24.04 LTS / CPU: `host` / VirtIO NIC `firewall=1`）

| VM 名 | IP | 役割 | vCPU / RAM / Disk | k3s Label / Taint |
|---|---|---|---|---|
| `ctfd-vm` | `10.10.20.10` | CTFd（Docker Compose 単体） | 2 / 4 GB / 32 GB | k3s 非参加 |
| `k3s-cp-01` | `10.10.20.11` | Tier 1: Control-Plane | 2 / 4 GB / 40 GB | `node-role.kubernetes.io/control-plane=true:NoSchedule` |
| `k3s-sys-01` | `10.10.20.20` | Tier 2: System Worker | 4 / 8 GB / 100 GB | `ctf.io/pool=system` / `ctf.io/pool=system:NoSchedule` |
| `k3s-chall-01` | `10.10.20.31` | Tier 3: Challenge Worker #1 | 4–8 / 8–16 GB / 80 GB | `ctf.io/pool=challenge` / `ctf.io/pool=challenge:NoSchedule` |
| `k3s-chall-02` | `10.10.20.32` | Tier 3: Challenge Worker #2（任意） | 4–8 / 8–16 GB / 80 GB | 同上 |

### 2.3 k3s `/etc/rancher/k3s/config.yaml`

<details>
<summary>Tier 1 (`k3s-cp-01`) / Tier 2 (`k3s-sys-01`) / Tier 3 (`k3s-chall-01`)</summary>

**`k3s-cp-01`:**
```yaml
write-kubeconfig-mode: "0600"
node-ip: "10.10.20.11"
tls-san: ["10.10.20.11", "k3s-cp-01.internal"]
cluster-cidr: "10.42.0.0/16"
service-cidr: "10.43.0.0/16"
flannel-backend: "none"
disable-network-policy: true
disable-kube-proxy: true
disable: [traefik, servicelb]
node-taint: ["node-role.kubernetes.io/control-plane=true:NoSchedule"]
kube-apiserver-arg:
  - "enable-admission-plugins=NodeRestriction"
  - "audit-log-path=/var/log/k3s-audit.log"
  - "audit-log-maxage=30"
  - "audit-log-maxbackup=10"
  - "audit-log-maxsize=100"
  - "profiling=false"
kube-controller-manager-arg: ["terminated-pod-gc-threshold=100", "profiling=false"]
kube-scheduler-arg: ["profiling=false"]
```

**`k3s-sys-01`:**
```yaml
server: "https://10.10.20.11:6443"
token-file: "/etc/rancher/k3s/node-token"
node-ip: "10.10.20.20"
node-label: ["ctf.io/pool=system"]
node-taint: ["ctf.io/pool=system:NoSchedule"]
kubelet-arg: ["protect-kernel-defaults=true", "read-only-port=0", "streaming-connection-idle-timeout=5m"]
```

**`k3s-chall-01`**（`k3s-chall-02` は `node-ip: 10.10.20.32`）:
```yaml
server: "https://10.10.20.11:6443"
token-file: "/etc/rancher/k3s/node-token"
node-ip: "10.10.20.31"
node-label: ["ctf.io/pool=challenge"]
node-taint: ["ctf.io/pool=challenge:NoSchedule"]
kubelet-arg:
  - "pod-max-pids=256"
  - "protect-kernel-defaults=true"
  - "read-only-port=0"
  - "eviction-hard=memory.available<500Mi,nodefs.available<10%,imagefs.available<15%"
  - "image-gc-high-threshold=75"
  - "image-gc-low-threshold=60"
  - "system-reserved=cpu=500m,memory=1Gi,ephemeral-storage=5Gi"
  - "kube-reserved=cpu=500m,memory=1Gi,ephemeral-storage=5Gi"
```
</details>

> `protect-kernel-defaults=true` を使うため、全 Worker に `/etc/sysctl.d/90-kubelet.conf` を事前適用すること（Phase 1 参照）。

---

## 3. Proxmox Firewall & 外部公開設計

### 3.1 Datacenter IPSet (`/etc/pve/firewall/cluster.fw`, `enable: 1`)

- `admin-mgmt`: `192.168.1.50/32`（管理端末）
- `proxmox-host`: `192.168.1.10/32`, `10.10.20.1/32`
- `rfc1918-lan`: `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `169.254.0.0/16`
- `ctfd-vm`: `10.10.20.10/32` / `k3s-cp`: `10.10.20.11/32` / `k3s-sys`: `10.10.20.20/32` / `k3s-chall`: `10.10.20.31/32`, `10.10.20.32/32`

### 3.2 主要 Firewall ルール

- **Proxmox Host (`IN: DROP`, `OUT: ACCEPT`)**: `+admin-mgmt` の `TCP 8006, 22` のみ `ACCEPT`、`+k3s-chall` からの全通信を `DROP`。
- **`k3s-cp-01` (`IN: DROP`, `OUT: ACCEPT`)**: `IN ACCEPT` は `+k3s-sys/+k3s-chall/+admin-mgmt`→`TCP 6443`、`+k3s-sys/+k3s-chall`→`UDP 8472, TCP 4240`、`+admin-mgmt`→`TCP 22`。
- **`k3s-sys-01` (`IN: DROP`, `OUT: ACCEPT`)**: `IN ACCEPT` は `+k3s-chall`→`TCP 5000`（Zot）、`+k3s-chall/+k3s-cp`→`UDP 8472, TCP 4240`、`+k3s-cp`→`TCP 10250`、`+admin-mgmt`→`TCP 22`。`+k3s-chall`→`TCP 5432, 6379, 22` を明示 `DROP`。
- **`ctfd-vm` (`IN: DROP`, `OUT: ACCEPT`)**: `+admin-mgmt`→`TCP 22` のみ `ACCEPT`、k3s 全ノードからの `IN` を `DROP`。

**Tier 3 `k3s-chall-*`（`IN: DROP`, `OUT: DROP` — 上から順に評価）:**

| 順 | DIR | ACTION | 相手 | PROTO/PORT | 用途 |
|---|---|---|---|---|---|
| 1 | `OUT` | `DROP` | `+proxmox-host`, `+ctfd-vm`, `+k3s-chall` | `ANY` | 管理面・CTFd・同層横展開を遮断 |
| 2 | `OUT` | `DROP` | `+k3s-sys` (`5432,6379,22`), `+k3s-cp` (`2379:2380,22`) | `TCP` | DB/Redis/etcd/SSH 明示遮断 |
| 3 | `OUT` | `ACCEPT` | `+k3s-cp` | `TCP 6443` | kube-apiserver |
| 4 | `OUT` | `ACCEPT` | `+k3s-sys` | `TCP 5000, 8080`, `UDP 8472` | Zot Pull / API 内部通知 / Cilium VXLAN |
| 5 | `OUT` | `ACCEPT` | `+k3s-cp`, `+k3s-sys` | `TCP 4240`, `ICMP` | Cilium Health |
| 6 | `OUT` | `DROP` | `+rfc1918-lan`, `ANY` | `ANY` | 内部網・外部通信遮断（導入時のみ一時 `TCP 443` 許可） |
| 7 | `IN` | `ACCEPT` | `ANY`（非 `+rfc1918-lan` 推奨） | `TCP 30000:31000`, `32000:32767` | Pwn / SSH 公開ポート |
| 8 | `IN` | `ACCEPT` | `+k3s-sys` | `UDP 8472`, `TCP 4240, 4244` | Cilium VXLAN / Health / Hubble |
| 9 | `IN` | `ACCEPT` | `+k3s-cp`, `+k3s-sys` | `TCP 10250` | kubelet |
| 10 | `IN` | `ACCEPT` | `+admin-mgmt` | `TCP 22` | 緊急保守 SSH |

### 3.3 外部公開・ドメイン分離

運営系と問題系を**別 eTLD+1** に分離して XSS からの Cookie 汚染を防ぎ、さらに `portal.*`（player 専用）と `admin.*`（運営・作問者専用 / Cloudflare Access 2FA）を分離する。

| 用途 | ドメイン例 | Tunnel / 経路 |
|---|---|---|
| CTFd | `ctf.example.org` | Tunnel `ctfd-vm` → `http://ctfd:8000`（Compose）または `http://localhost:8000`（`REVERSE_PROXY=true` 推奨） |
| CTFbasis 参加者ポータル | `portal.example.org` | Tunnel `ctfbasis-k3s` → `http://traefik.kube-system.svc.cluster.local:80` |
| CTFbasis 運営・作問 | `admin.example.org`（Access 2FA） | Tunnel `ctfbasis-k3s` → `http://traefik.kube-system.svc.cluster.local:80` |
| Web 問題 | `*.challs-xxx.com` (`web-<id>`, `inst-<id>`) | Tunnel `ctfbasis-k3s` → 同上（Cloudflare Edge TLS 終端 → Traefik `web` `:80`） |
| Pwn / SSH | `play.challs-xxx.com`（DNS Only） | ルーター PF `TCP 30000-31000, 32000-32767` → `10.10.20.31`（`externalTrafficPolicy: Local`） |

- **Cloudflare Tunnel（2 本構成）**: `ctfbasis-k3s` は Public Hostname 3 件（`portal.*`, `admin.*`, `*.challs-xxx.com`）すべてを `http://traefik.kube-system.svc.cluster.local:80` へ転送（`/api/*` も Traefik `IngressRoute` が振り分け）。`ctfd-vm` は `ctf.example.org` のみを転送（画面操作の詳細は [cloudflare-tunnel-guide.md](cloudflare-tunnel-guide.md)）。
- **Cloudflare Access（2FA）**: Zero Trust → Access → Applications → **Self-hosted** で `admin.example.org`（**Path は空**＝ホスト全体保護）を登録し、Allow ポリシーに運営・作問者メール（One-time PIN 等）を指定。
- **100 MB アップロード上限**: Cloudflare 無料枠は 1 リクエスト 100 MB 超で `413` となるため、100 MB 超の `.tar` アップロード時は管理端末から `kubectl -n ctf-system port-forward svc/challenge-api 8080:8080` 経由で直接 API へ送信する（本番は `ADMIN_HOST` 検証があるため `-H "Host: admin.example.org"` を付与）。
- **Challenge Worker 2 台以上**: ルーター直転送のままでは `Local` で別ノード着信パケットが破棄されるため、L4 LB を挟むか `NODEPORT_EXTERNAL_TRAFFIC_POLICY=Cluster` を使用する。

---

## 4. IaC マニフェスト一覧

| パス | 内容 |
|---|---|
| [k8s/platform/helmfile.yaml](../k8s/platform/helmfile.yaml) | 基盤アドオンデプロイ（`stage=base`: Cilium / cert-manager / Traefik） |
| [k8s/platform/cilium/values.yaml](../k8s/platform/cilium/values.yaml) | eBPF kube-proxy 置換 + Hubble |
| [k8s/platform/cert-manager/internal-ca.yaml](../k8s/platform/cert-manager/internal-ca.yaml) | 内部 Root CA + Zot TLS 証明書 (`zot-tls-secret`) |
| [k8s/platform/traefik/values.yaml](../k8s/platform/traefik/values.yaml) | System Worker 固定 Traefik v3（`web` `:80`） |
| [k8s/platform/zot/zot.yaml](../k8s/platform/zot/zot.yaml) | Zot TLS + `externalIPs` + Push(`api-pusher`) / Pull(`node-puller`) RBAC 分離 |
| [k8s/platform/kube-system/local-path-config.yaml](../k8s/platform/kube-system/local-path-config.yaml) | `local-path-provisioner` helper Pod の System Worker 固定 |
| [k8s/platform/policies/](../k8s/platform/policies/kustomization.yaml) | `RuntimeClass` (`gvisor`/`runc`/`kata`), `ValidatingAdmissionPolicy`, `CCNP` 隔離, `CNP` Zot ノード Pull 許可 |
| [k8s/apps/base/](../k8s/apps/base/kustomization.yaml) | Namespace (PSA), RBAC, Postgres, Redis, `challenge-api`, `web`, 標準 NetworkPolicy |
| [k8s/apps/overlays/prod-proxmox/](../k8s/apps/overlays/prod-proxmox/kustomization.yaml) | 本番 env・`zot-tls-secret` (`ca.crt` のみマウント)・`IngressRoute`・`cloudflared`・System 配置パッチ |

---

## 5. ホスト側設定（Zot `registries.yaml` / gVisor）

### 5.1 Zot `htpasswd` Secret & Challenge Worker `registries.yaml`

```bash
# Control-Plane: Zot ユーザー作成（Push 用 / Pull 専用）
htpasswd -nbB api-pusher '<API_PUSHER_PASS>' > /tmp/zot-htpasswd
htpasswd -nbB node-puller '<NODE_PULLER_PASS>' >> /tmp/zot-htpasswd
kubectl -n ctf-system create secret generic zot-htpasswd \
  --from-file=htpasswd=/tmp/zot-htpasswd --dry-run=client -o yaml | kubectl apply -f -
rm -f /tmp/zot-htpasswd

# Control-Plane: 内部 CA 出力 → 各 Challenge Worker の /etc/rancher/k3s/certs/ctf-internal-ca.crt (0644) へ配布
kubectl -n cert-manager get secret ctf-internal-root-ca-secret \
  -o jsonpath='{.data.ca\.crt}' | base64 -d > /tmp/ctf-internal-ca.crt
```

各 Challenge Worker の `/etc/rancher/k3s/registries.yaml`（`chmod 600`、`systemctl restart k3s-agent`）：
```yaml
mirrors:
  "zot.ctf-system.svc.cluster.local:5000":
    endpoint: ["https://10.10.20.20:5000"]
configs:
  "10.10.20.20:5000":
    auth: { username: "node-puller", password: "<NODE_PULLER_PASS>" }
    tls:  { ca_file: "/etc/rancher/k3s/certs/ctf-internal-ca.crt", insecure_skip_verify: false }
  "zot.ctf-system.svc.cluster.local:5000":
    auth: { username: "node-puller", password: "<NODE_PULLER_PASS>" }
    tls:  { ca_file: "/etc/rancher/k3s/certs/ctf-internal-ca.crt", insecure_skip_verify: false }
```

### 5.2 Challenge Worker gVisor (`runsc`) 設定

`/etc/containerd/runsc.toml`:
```toml
log_path = "/var/log/runsc/%ID%/shim.log"
log_level = "warning"
[runsc_config]
  platform = "systrap"
  network = "sandbox"
  directfs = "true"
```

`/var/lib/rancher/k3s/agent/etc/containerd/config-v3.toml.tmpl`（k3s `v1.31.6+k3s1` 以降は containerd v2.0 / version = 3）：
```toml
{{ template "base" . }}
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runsc]
  runtime_type = "io.containerd.runsc.v1"
[plugins.'io.containerd.cri.v1.runtime'.containerd.runtimes.runsc.options]
  TypeUrl = "io.containerd.runsc.v1.options"
  ConfigPath = "/etc/containerd/runsc.toml"
```

---

## 6. 段階構築 Runbook（Phase 1–5）

### Phase 1: VM・OS・Proxmox FW・CTFd
1. §2.2 の VM を作成（CPU `host`、NIC `firewall=1`）。全 VM で SSH 鍵認証のみ・Swap 無効・時刻同期を有効化。
2. Worker VM に sysctl を適用：
   ```bash
   printf 'vm.overcommit_memory=1\nkernel.panic=10\nkernel.panic_on_oops=1\nfs.inotify.max_user_instances=8192\nfs.inotify.max_user_watches=524288\n' \
     | sudo tee /etc/sysctl.d/90-kubelet.conf && sudo sysctl --system
   ```
3. §3 の Proxmox FW を適用（Phase 2–4 の導入中のみ `k3s-chall-*` に一時 `OUT ACCEPT TCP 443` を許可）。
4. `ctfd-vm` に CTFd と [ctfd-plugin/](../ctfd-plugin/README.md) をデプロイし、専用 `cloudflared` で公開。

### Phase 2: 3 層 k3s + 基盤アドオン Stage 1
```bash
# k3s-cp-01 (config.yaml 配置後 / containerd 2.0 + 最新 gVisor 対応のため v1.31.6+k3s1 以上を使用)
curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION="v1.31.6+k3s1" sh -s - server
mkdir -p ~/.kube && sudo cp /etc/rancher/k3s/k3s.yaml ~/.kube/config && sudo chown "$(id -u):$(id -g)" ~/.kube/config && chmod 600 ~/.kube/config && export KUBECONFIG=~/.kube/config
# k3s-sys-01 / k3s-chall-* (node-token 0600 + config.yaml 配置後)
curl -sfL https://get.k3s.io | INSTALL_K3S_VERSION="v1.31.6+k3s1" sh -s - agent

# helm / helmfile 未導入の場合
curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3 | bash
curl -fsSL https://github.com/helmfile/helmfile/releases/download/v1.9.0/helmfile_1.9.0_linux_amd64.tar.gz | sudo tar -xz -C /usr/local/bin helmfile

# Stage 1: Cilium / cert-manager / Traefik + local-path-provisioner 固定（実 IP が異なる場合は cilium/internal-ca/zot の IP を先に置換）
helmfile -f k8s/platform/helmfile.yaml -l stage=base sync
kubectl apply -f k8s/platform/kube-system/local-path-config.yaml
```
`local-path-provisioner` Deployment にも `nodeSelector: {ctf.io/pool: system}` と `ctf.io/pool=system:NoSchedule` Toleration を付与して `k3s-sys-01` に固定する。

### Phase 3: 内部 CA + Zot Stage 2 + `registries.yaml`
```bash
kubectl create namespace ctf-system --dry-run=client -o yaml | kubectl apply -f -
kubectl apply -f k8s/platform/cert-manager/internal-ca.yaml
kubectl -n ctf-system wait --for=condition=Ready certificate/zot-tls-cert --timeout=120s
# §5.1 の zot-htpasswd Secret 作成後に Zot をデプロイ
kubectl apply -f k8s/platform/zot/zot.yaml
kubectl -n ctf-system rollout status deploy/zot --timeout=120s
# 内部 Root CA をエクスポートして各 Challenge Worker へ scp
kubectl -n cert-manager get secret ctf-internal-root-ca-secret \
  -o jsonpath='{.data.ca\.crt}' | base64 -d > /tmp/ctf-internal-ca.crt
scp /tmp/ctf-internal-ca.crt <USER>@<CHALLENGE_WORKER_IP>:/tmp/ctf-internal-ca.crt
```
続けて各 Challenge Worker に `/tmp/ctf-internal-ca.crt`（`/etc/rancher/k3s/certs/ctf-internal-ca.crt`）と §5.1 の `registries.yaml` を配置し `k3s-agent` を再起動する。

### Phase 4: gVisor + セキュリティポリシー適用
```bash
# 各 Challenge Worker で runsc 導入（公式アーカイブ gvisor.tar.zstd / gvisor.tar.bz2）
ARCH=$(uname -m); URL="https://storage.googleapis.com/gvisor/releases/release/latest/${ARCH}"
curl -fSLO "${URL}/gvisor.tar.zstd" && curl -fSLO "${URL}/gvisor.tar.zstd.sha512"
sha512sum -c gvisor.tar.zstd.sha512
sudo tar --zstd -xf gvisor.tar.zstd -C /usr/local/bin
rm -f gvisor.tar.zstd gvisor.tar.zstd.sha512
# §5.2 の runsc.toml / config-v3.toml.tmpl 配置後に k3s-agent 再起動
# ★ ここで Proxmox FW の k3s-chall-* 一時 OUT TCP 443 を無効化

# RuntimeClass / VAP / CCNP / CNP (Zot ノード Pull 許可) 一括適用
kubectl apply -k k8s/platform/policies
```

### Phase 5: CTFbasis 本体デプロイ
1. 本番用ドメイン・イメージタグを [k8s/apps/overlays/prod-proxmox/](../k8s/apps/overlays/prod-proxmox/kustomization.yaml)（`kustomization.yaml`, `ingressroutes.yaml`, `patch-prod-env.yaml`）に反映する（`v*` タグ push で [.github/workflows/release.yml](../.github/workflows/release.yml) が `ghcr.io/<owner>/ctfbasis-{api,web}` を公開）。
2. `ctf-system` に本番 Secret を作成（Git 管理外）：
   - `ctfbasis-secrets`: `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `REDIS_PASSWORD`, `JWT_SECRET`（64 文字以上）, `INTERNAL_API_TOKEN`（64 文字以上）, `REGISTRY_PUSH_USERNAME` (`api-pusher`), `REGISTRY_PUSH_PASSWORD`, `CTFD_SSO_SECRET`（初回管理者作成用に任意で `BOOTSTRAP_ADMIN_USERNAME` / `BOOTSTRAP_ADMIN_PASSWORD`［12 文字以上］を追加可。作成完了後は Secret から削除推奨）
   - `cloudflared-token`: `TUNNEL_TOKEN`
3. マニフェスト適用 & ロールアウト確認（DB マイグレーションは `challenge-api` 起動時に `AUTO_MIGRATE=true` で自動実行）：
   ```bash
   kubectl apply -k k8s/apps/overlays/prod-proxmox
   kubectl -n ctf-system rollout status deploy/postgres deploy/redis deploy/challenge-api deploy/web deploy/cloudflared
   ```
4. ルーター PF（`TCP 30000-31000, 32000-32767` → `10.10.20.31`）と Cloudflare DNS / Tunnel（§3.3 の 2 本・Public Hostname 登録）・`admin.example.org` の Cloudflare Access（Self-hosted、Path 空）を設定。

### 本番公開前 検証チェックリスト
- [ ] `k3s-chall-01` から Proxmox `:8006` / CTFd / LAN / Postgres `:5432` がタイムアウト（DROP）
- [ ] `cilium status` が `KubeProxyReplacement: True`、基盤 Pod はすべて `k3s-sys-01` 稼働
- [ ] Zot: `node-puller` で Pull 成功・Push `403`、無認証 `401`
- [ ] `gvisor` Pod で `dmesg` に `Starting gVisor...`、特権 Pod / `hostPath` / `ctf-system` への不適切配置が VAP で拒否
- [ ] `ALLOW_SELF_REGISTER=false` で `/api/auth/register` が `403`、player による管理 API が `403`
- [ ] 全 5 種起動（`web_shared`, `web_private`, `pwn`, `ssh`, `boot2root`）、SSH コンテナ内からの Zot/DB 到達遮断 & 他インスタンス `/internal/.../credentials` `401` & ServiceAccount 未マウント

---

## 7. 任意オプション & インシデント対応

- **標準監視 & Discord 通知**: `metrics-server` + `/admin` 管理画面 + Cilium Hubble UI（`kubectl -n kube-system port-forward svc/hubble-ui 12000:80`）+ [cluster-monitor.yaml](../k8s/apps/overlays/prod-proxmox/cluster-monitor.yaml)（5 分おきの軽量 CronJob でノード CPU/RAM・異常 Pod・`/health`・バックアップ失敗を検知）。`ctf-system` に `discord-alert-webhook` Secret（`WEBHOOK_URL`）を作成すると Discord へ通知される。
- **PostgreSQL 自動バックアップ**: [postgres-backup.yaml](../k8s/apps/overlays/prod-proxmox/postgres-backup.yaml) が 30 分おきに `pg_dump` を `postgres-backup-pvc` へ最新 48 世代（24h 分）圧縮保存（`Prune=false` で保護）。
- **拡張監視（任意）**: 長期ログやホスト異常検知が必要な場合のみ、`k3s-sys-01` 固定で `kube-prometheus-stack` / `loki` / `alloy`、`k3s-chall-*` 向け `tetragon` を追加。
- **GitOps（任意）**: [k8s/platform/argocd/values.yaml](../k8s/platform/argocd/values.yaml)（`helmfile -f k8s/platform/helmfile.yaml -l stage=gitops sync`）で `k3s-sys-01` 固定の軽量 Argo CD を導入可能。`prod-proxmox` と `k8s/platform/policies` のみを同期対象とし、Helmfile 基盤と Secret 実値は手動管理とする。
- **Cloudflare Access JWT 二重検証（任意）**: `challenge-api` 側で `Cf-Access-Jwt-Assertion` ヘッダを Cloudflare JWKS（`AUD` / `iss`）で検証する多層防御が必要な場合、`RequireAdminHost` ミドルウェアに検証処理を追加する。

| 事象 | 一次対応 | 復旧 |
|---|---|---|
| Challenge Worker 侵害疑い | Proxmox で該当 VM の NIC 切断 / スナップショット取得 / `qm stop` | クリーンイメージから再作成、`node-puller`・k3s トークン更新、原因問題を非公開化 |
| 特定問題で gVisor 非互換 | 問題の `runtime_class` を一時 `runc` に変更（全体既定 `gvisor` は維持） | イメージ修正後に既定へ戻す |
| `challenge-api` 障害 | `kubectl -n ctf-system rollout undo deploy/challenge-api` | DB 変更を戻す場合は `pg_dump` 後に該当マイグレーションを Down |
| Proxmox FW 誤設定 | Proxmox コンソールで `pve-firewall stop` → 修正 → `start` | `/etc/pve/firewall/*.fw` バックアップから復元 |

---

## 8. バックエンド環境変数リファレンス

| 環境変数 | `prod-proxmox` | `dev-k3d` | 用途 |
|---|---|---|---|
| `REGISTRY_URL` | `zot.ctf-system.svc.cluster.local:5000` | `k3d-ctfbasis-reg:5000` | OCI Registry 接続先 |
| `REGISTRY_CA_CERT_FILE` | `/etc/ctfbasis/ca/ca.crt` | `""` | Zot 内部 Root CA（`zot-tls-secret` の `ca.crt` のみマウント） |
| `REGISTRY_PUSH_USERNAME` / `PASSWORD` | `api-pusher` / Secret | `""` | Zot Push 用 Basic 認証 |
| `REGISTRY_INSECURE` | `false` | `true` | HTTP レジストリ許可 |
| `DEFAULT_RUNTIME_CLASS` | `gvisor` | `none` | 既定 RuntimeClass（`gvisor`/`runc`/`kata`/`none`） |
| `CHALLENGE_NODE_POOL` | `challenge` | `challenge` | 問題 Pod の `ctf.io/pool` 隔離 |
| `WEB_REQUIRE_NON_ROOT` | `false`（厳格運用は `true`） | `false` | Web 問題に `runAsNonRoot: true` を強制（[作問ガイド](challenge-authoring-guide.md)） |
| `ALLOW_SELF_REGISTER` | `false` | `true` | `/api/auth/register` 許可（本番は CTFd SSO のみ） |
| `ADMIN_HOST` | `admin.example.org` | `""` | 運営・作問者専用ホスト（設定時、非該当ホストの運営 API・パスワードログインを `404` 遮断） |
| `BOOTSTRAP_ADMIN_USERNAME` / `PASSWORD` | Secret（任意・作成後削除） | `""` | `admin` が 0 人の起動時のみ初期管理者を 1 回作成（`DEBUG=false` は 12 文字以上） |
| `COOKIE_SECURE` | `true` | `false` | `ctfbasis_refresh_token` HttpOnly Cookie の `Secure` 属性 |
| `AUTO_MIGRATE` | `true` | `true` | `challenge-api` 起動時の自動 DB マイグレーション有効化 |
| `REDIS_URL` / `REDIS_PASSWORD` | `redis://redis.ctf-system...:6379` / Secret | 同左 / 任意 | レート制限・SSO `nonce` リプレイ防止（[redis.yaml](../k8s/apps/base/redis.yaml) で `--maxmemory 192mb --maxmemory-policy allkeys-lru` による OOM 防止） |
| `CTFD_SSO_SECRET` / `CTFD_SSO_MAX_SKEW_SECONDS` | 64 文字以上 / `120` | 任意 / `120` | CTFd SSO 署名検証（[SSO 契約](ctfd-sso-contract.md)） |
| `MAX_ARTIFACT_MB` | `512` | `512` | tar アップロード上限 MB |
| `MAX_INSTANCES_PER_USER` / `MAX_TOTAL_INSTANCES` | `3` / `100` | `3` / `100` | 同時起動上限（ユーザー別 / 全体、`0` で無制限） |
| `RATE_LIMIT_AUTH_PER_MIN` / `SPAWN_PER_MIN` | `20` / `10` | `20` / `10` | Redis レート制限（回/分、`0` で無効） |
| `BASE_DOMAIN` / `CONNECT_HOST` | `challs-xxx.com` / `play.challs-xxx.com` | `127.0.0.1.nip.io` / `127.0.0.1` | Web 問題親ドメイン / Pwn・SSH 接続先 |
| `INTERNAL_API_TOKEN` / `INTERNAL_API_BASE_URL` | 64 文字以上 / `http://challenge-api...:8080` | dev 値 / 同左 | SSH 資格情報コールバック HMAC 派生鍵 & URL |
| `TCP_PORT_RANGE_START`–`END` | `30000`–`31000` | `30000`–`30009` | Pwn NodePort 範囲 |
| `SSH_PORT_RANGE_START`–`END` | `32000`–`32767` | `32000`–`32009` | SSH / Boot2Root NodePort 範囲 |
| `INGRESS_ENTRYPOINT` / `TLS_ENABLED` / `URL_SCHEME` / `PUBLIC_PORT` | `web` / `false` / `https` / `0` | `web` / `false` / `http` / `8080` | Traefik IngressRoute & 公開 URL 生成設定 |
| `NODEPORT_EXTERNAL_TRAFFIC_POLICY` | `Local` | `Local` | NodePort Service の `externalTrafficPolicy` |
