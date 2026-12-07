# CTFbasis k3s 運用ガイド（k8s 初学者向け）

> ⚠️ **[2026-11-15 注記] 本ガイド内の以下の記述は初期設計時点のものです（履歴保持のため本文は残しています）：**
> - `pwn` チャレンジは `ctf-shared` の共有 Pod ではなく、専用 Namespace（`inst-<instanceID>`）＋ NodePort 方式で実装されています。
> - 専用インスタンスの Namespace 名は `inst-<user>-<chall>` ではなく **`inst-<instanceID>`** です。
> - `traefik-custom.yaml` の TCP エントリポイント（`30000` / `32000`）は NodePort 直結方式への移行により現在未使用であり、動的ポート割当と衝突するため削除予定です。
> - `MAX_INSTANCES_PER_USER` 制限および TTL `cleanup worker` はすでに実装済みです。最新状況は [status-and-security-audit.md](status-and-security-audit.md) を参照してください。

CTFbasis の実行基盤である k3s を「概念理解 → セットアップ → 日常運用」まで通して学ぶためのガイド

- 対象リポジトリ: [sunak-tech/CTFbasis (premain)](https://github.com/sunak-tech/CTFbasis/tree/premain)
- 前提: Kubernetes 系を触ったことがない状態から、CTFbasis の開発を通して k3s を理解する
- 読み方: Part 1（概念）→ Part 2（セットアップ）→ Part 3（運用）→ Part 4（学習ロードマップ）の順。まず Part 1 で用語のイメージを掴んでから手を動かすと迷子になりにくい

> このガイドは premain ブランチの実マニフェスト（`k8s/`）・スクリプト（`scripts/`）を読み取って書いています。コマンドやリソース名は実際の構成に一致させています。

---

## Part 0: なぜ k3s なのか（1 分で全体像）

CTFbasis がやりたいことは「参加者がリンクを踏んだら、その問題専用のコンテナを起動して URL/接続情報を返す」こと。これは要するに **コンテナを動的に大量に作っては消す** 作業です。

- `docker run` を手で叩くのは、台数が増えると破綻する（IP/ポート管理、死活監視、隔離、後片付けが手作業になる）
- Kubernetes はこの「コンテナ群の生成・配置・公開・監視・削除」を宣言的に自動化するシステム
- ただしフル Kubernetes は重い。**k3s は Rancher 製の軽量 Kubernetes** で、単一 VM でも動き、CTF 規模にちょうどよい
- **k3d は「Docker の中で k3s を動かす」開発用ラッパー**。あなたのローカル PC で本番同等の環境を使い捨てで作れる

```
Docker を手で管理  ──▶  破綻する（台数・隔離・後片付け）
        ↓
Kubernetes に任せる ──▶  宣言的に自動化（重い）
        ↓
k3s（軽量版）      ──▶  単一 VM で本番運用（CTFbasis 本番）
        ↓
k3d（k3s in Docker）──▶  ローカルで使い捨て開発（あなたの PC）
```

CTFbasis から見ると、Go の API サーバが k3s に「このイメージでコンテナを 1 個立てて、この URL で公開して」と client-go 経由で命令し、k3s がその通りにコンテナ（Pod）を起動して Traefik で公開する、という関係です。

---

## Part 1: Kubernetes / k3s の概念（初学者向け）

### 1.1 Docker との対応で覚える

Kubernetes の用語は最初とっつきにくいですが、あなたが慣れている Docker と対応づけると一気に腹落ちします。

| Docker の概念 | Kubernetes の概念 | ひとことで |
|---|---|---|
| `docker run` した 1 コンテナ | **Pod** | 実行単位。1 個以上のコンテナの入れ物。CTFbasis では基本 1 Pod=1 コンテナ |
| （手動で複数起動して管理） | **Deployment** | 「Pod を N 個、この状態で維持して」と宣言する管理者。落ちたら自動で再起動 |
| `docker network` + 固定名 | **Service** | Pod は使い捨てで IP が変わるので、安定した内部名/IP を与える窓口 |
| `-p 80:8080` のポート公開 | **Ingress / IngressRoute** | 外部 URL（ホスト名）を内部 Service に振り分ける入口。CTFbasis は Traefik の `IngressRoute` |
| `docker-compose.yml` | **マニフェスト (YAML)** | 欲しい状態を宣言的に書いたファイル。`kubectl apply` で反映 |
| コンテナ群の論理的な区切り | **Namespace** | リソースをグループ分けする仕切り。CTFbasis は `ctf-system` / `ctf-shared` / `inst-*` |
| Docker Engine | **kubelet + containerd** | 各ノードで実際にコンテナを動かす部分。k3s は containerd 内蔵 |
| `docker ps` / `docker logs` | `kubectl get pods` / `kubectl logs` | 状態確認・ログ確認 |

### 1.2 一番大事な考え方：「宣言的」であること

Docker は「これを実行しろ（命令的）」。Kubernetes は「**最終的にこうなっていてほしい**（宣言的）」を書きます。

- あなたは「web コンテナを 1 個、この URL で公開した状態にして」と YAML に書く
- k8s は現状と見比べて、足りなければ作り、余れば消し、落ちれば作り直して、**その状態を維持し続ける**（reconciliation loop = 調整ループ）

これが CTFbasis にとって決定的に便利です。チャレンジ Pod が落ちても k8s が勝手に立て直すし、TTL で消すときも「その Namespace を消す」と宣言すれば中身ごと片付きます。

### 1.3 リソースの階層（CTFbasis の web 問題を例に）

参加者に 1 個の Web 問題を公開するとき、内部では 4 つのリソースがセットで作られます。

```mermaid
flowchart TB
    IR["IngressRoute<br/>web-abc123.challs.example.com への<br/>アクセスを Service に振り分け"]
    SVC["Service (chall-abc123)<br/>安定した内部名 :80 → Pod:8080"]
    DEP["Deployment (chall-abc123)<br/>Pod を 1 個維持"]
    POD["Pod<br/>問題コンテナ (image, internal_port)"]
    NP["NetworkPolicy<br/>通信を隔離 (Traefik からのみ / DNS のみ外へ)"]

    IR --> SVC --> DEP --> POD
    NP -. 適用 .-> POD
```

- **Deployment** が Pod を作り、常に 1 個ある状態を保つ
- **Service** が Pod に安定した内部アドレスを与える（Pod が作り直されても Service 名は不変）
- **IngressRoute** が外部ホスト名を Service に接続する（Traefik が担当）
- **NetworkPolicy** が「Traefik からの受信のみ、外向きは DNS のみ」に絞ってコンテナを隔離する

CTFbasis の `runtime` パッケージ（k8s driver）は、この 4 点セットを client-go で組み立てて k3s に投入します。

### 1.4 k3s に最初から入っているもの

k3s は素の Kubernetes と違い、CTF 運用に必要なものが最初から同梱されています。ここが初学者にやさしいポイントです。

| 同梱コンポーネント | 役割 | CTFbasis での使い方 |
|---|---|---|
| **Traefik v3** | Ingress Controller（HTTP/TCP リバースプロキシ） | チャレンジの URL 振り分け・TCP 公開 |
| **containerd** | コンテナランタイム | Pod の実体を動かす |
| **CoreDNS** | クラスタ内 DNS | `postgres.ctf-system.svc.cluster.local` 等の名前解決 |
| **ServiceLB (Klipper)** | 軽量ロードバランサ | NodePort/LoadBalancer をホストポートに露出 |
| **local-path-provisioner** | ローカルディスクの永続ボリューム | PostgreSQL / レジストリのデータ保存 |

つまり別途 Ingress Controller や CNI を選定・導入する手間がなく、`curl -sfL https://get.k3s.io | sh -` の一発でこれらが揃います。

### 1.5 CTFbasis のクラスタ全体像

CTFbasis は 3 種類の Namespace で役割を分けています（実マニフェスト準拠）。

```mermaid
flowchart TB
    subgraph VM["単一 VM (k3s)"]
        API["Backend API (Go/Echo)<br/>client-go で k3s を操作"]
        subgraph sys["Namespace: ctf-system<br/>(基盤・常駐)"]
            PG["PostgreSQL"]
            RD["Redis (将来用)"]
            REG["Private Registry :5000"]
        end
        subgraph shared["Namespace: ctf-shared<br/>(全員共通・常駐)"]
            WS["web_shared / pwn の Pod<br/>Deployment+Service+IngressRoute"]
            NP1["NetworkPolicy: default-shared"]
        end
        subgraph inst["Namespace: inst-{user}-{chall}<br/>(動的・使い捨て)"]
            PU["専用インスタンス Pod<br/>+ IngressRoute or NodePort<br/>+ NetworkPolicy"]
        end
        TR["Traefik v3 (kube-system 内蔵)"]
    end
    CF["Cloudflare Tunnel<br/>*.challs.example.com"] --> TR
    TR --> WS
    TR --> PU
    API -->|client-go| sys
    API -->|client-go| shared
    API -->|client-go| inst
```

- `ctf-system`: DB・レジストリなど**常に動かす基盤**。手動デプロイ、めったに変更しない
- `ctf-shared`: web_shared/pwn の**常駐チャレンジ**。Publish 時に API が Pod を作る
- `inst-{user}-{chall}`: 動的インスタンス（フェーズ2以降）。参加者アクセスで作り、TTL で消す**使い捨て**

---

## Part 2: サーバーセットアップ

セットアップは 2 系統あります。まず **ローカル(k3d) で概念に慣れてから、本番(k3s) に進む** のが安全かつ理解も深まります。

### 2.1 ローカル開発環境（k3d）— まずここから

目的: あなたの PC / 開発 VM に本番同等の使い捨てクラスタを作り、壊しても一瞬で作り直せる状態にする。

前提: Docker が動いていること。

```bash
# 1) k3d をインストール
curl -s https://raw.githubusercontent.com/k3d-io/k3d/main/install.sh | bash

# 2) kubectl をインストール（未導入なら）
curl -LO "https://dl.k8s.io/release/$(curl -L -s https://dl.k8s.io/release/stable.txt)/bin/linux/amd64/kubectl"
sudo install -o root -g root -m 0755 kubectl /usr/local/bin/kubectl

# 3) クラスタ作成（リポジトリのスクリプトを使う）
cd CTFbasis
bash scripts/dev-cluster.sh
```

`scripts/dev-cluster.sh` は内部でこうしています（各ポートの意味を理解しておくと後で効きます）。

```bash
k3d cluster create ctfbasis-dev \
    --port "80:80@loadbalancer" \        # Web (HTTP) 入口
    --port "443:443@loadbalancer" \      # Web (HTTPS) 入口
    --port "30000-31000:30000-31000@loadbalancer" \  # pwn/TCP 用ポート範囲
    --port "32000-32767:32000-32767@loadbalancer" \  # SSH 用 NodePort 範囲
    --agents 1
```

- `--port A:B@loadbalancer` は「ホストのポート A を、クラスタ内のポート B に橋渡し」する設定。これがないとローカルからチャレンジに到達できません
- TCP/SSH のポート範囲は config（`TCP_PORT_RANGE_*` / `SSH_PORT_RANGE_*`）と一致させること

クラスタができたら基盤マニフェストを流し込みます。

```bash
# Namespace → 基盤 → 共通 の順で適用
bash scripts/init-manifests.sh

# 中身は実質これ:
#   kubectl apply -f k8s/system/namespace.yaml
#   kubectl apply -f k8s/shared/namespace.yaml
#   kubectl apply -f k8s/system/     # postgres, redis, registry
#   kubectl apply -f k8s/shared/     # networkpolicy
```

動作確認:

```bash
kubectl get nodes                    # ノードが Ready か
kubectl get pods -A                  # 全 Namespace の Pod 状態
kubectl get pods -n ctf-system       # DB/レジストリが Running か
kubectl get pods -n kube-system | grep traefik   # Traefik が動いているか
```

壊れたら作り直すのが k3d の醍醐味です。恐れずに実験してください。

```bash
k3d cluster delete ctfbasis-dev      # まるごと削除
bash scripts/dev-cluster.sh          # 数十秒で再作成
```

### 2.2 本番サーバー（k3s）

前提（`docs/deployment.md` 準拠）: Ubuntu 22.04 / Debian 12、CPU 2 コア以上、RAM 4 GB 以上（動的インスタンス多用なら 8 GB 推奨）、チャレンジ用の別ドメインが Cloudflare に移管済み。

```bash
# 1) リポジトリを配置
git clone https://github.com/sunak-tech/CTFbasis.git
cd CTFbasis

# 2) k3s + レジストリ + Traefik カスタム設定を一括セットアップ
sudo bash scripts/setup-k3s.sh
```

`scripts/setup-k3s.sh` がやっていること（理解しておくべき 3 点）:

1. **k3s 本体をインストール**（`curl -sfL https://get.k3s.io | sh -`）
2. **プライベートレジストリの信頼設定**を `/etc/rancher/k3s/registries.yaml` に書く。これで k3s が `registry.ctf-system...:5000` から HTTP で pull できる（自己署名/HTTP レジストリを許可）
3. **Traefik カスタム設定**を `/var/lib/rancher/k3s/server/manifests/traefik-custom.yaml` に配置 → k3s 再起動で反映

> 重要: k3s の Traefik は `HelmChartConfig` でカスタマイズします。`traefik.yaml` を直接編集してはいけません（k3s に上書きされます）。CTFbasis の `traefik-custom.yaml` は pwn 用 TCP エントリポイント（30000）と SSH 用（32000）を開けています。

続いて kubectl の設定と基盤デプロイ:

```bash
# kubectl が k3s を指すように
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
echo 'export KUBECONFIG=/etc/rancher/k3s/k3s.yaml' >> ~/.bashrc

# 基盤・共通マニフェストを適用
bash scripts/init-manifests.sh

# 環境変数を Secret として登録（.env を先に用意）
cp .env.example .env && vim .env    # JWT_SECRET / INTERNAL_API_TOKEN は必ず変更
kubectl create secret generic ctfbasis-env \
  --from-env-file=.env -n ctf-system
```

> 本番の必須チェック: `config.Load()` は `DEBUG != true` のとき `JWT_SECRET` と `INTERNAL_API_TOKEN` が `changeme` のままだと起動失敗します。必ずランダム値に変更してください。

### 2.3 ネットワーク公開（Cloudflare Tunnel）

k3s 内の Traefik を Cloudflare Tunnel 経由で公開します。ワイルドカードを 1 回設定すれば、以降ホスト名が動的に増減しても Tunnel 設定は不変です。

```yaml
# /root/.cloudflared/config.yml
tunnel: <tunnel-id>
credentials-file: /root/.cloudflared/<tunnel-id>.json
ingress:
  - hostname: "*.challs.example.com"    # チャレンジ用の別ドメイン
    service: http://localhost:80         # k3s の Traefik (ServiceLB) へ
  - service: http_status:404             # catch-all（必須）
```

```bash
# ワイルドカード CNAME を作成
cloudflared tunnel route dns <tunnel-name> "*.challs.example.com"
# cloudflared をサービスとして常駐
cloudflared service install
```

- Web 系（HTTP）はこれで完結。無料 Universal SSL が `*.challs.example.com`（別ドメインの第 1 階層）をカバー
- SSH/TCP 系はワイルドカードではカバーできないため、IP+ポート直教示、または Cloudflare Tunnel の TCP ingress（`service: tcp://localhost:<port>`）で個別に対応

---

## Part 3: 日常運用

### 3.1 まず覚える kubectl コマンド（これだけで 8 割いける）

```bash
# --- 状態を見る ---
kubectl get pods -A                          # 全 Pod をざっと確認
kubectl get pods -n ctf-shared               # 特定 Namespace の Pod
kubectl get pods -n ctf-shared -o wide       # ノード/IP 付きで詳細
kubectl get all -n ctf-system                # Deployment/Service/Pod をまとめて
kubectl get events -n ctf-shared --sort-by=.lastTimestamp   # 直近イベント（トラブル調査の起点）

# --- 中身を掘る ---
kubectl describe pod <pod名> -n ctf-shared   # Pod の詳細（起動失敗理由はほぼここに出る）
kubectl logs <pod名> -n ctf-shared           # ログ
kubectl logs <pod名> -n ctf-shared -f        # ログを追従（-f = follow）
kubectl logs <pod名> -n ctf-shared --previous # 直前にクラッシュしたコンテナのログ

# --- 中に入る / 疎通確認 ---
kubectl exec -it <pod名> -n ctf-shared -- /bin/sh   # コンテナ内でシェル
kubectl port-forward svc/postgres 5432:5432 -n ctf-system  # ローカルから DB に直接繋ぐ

# --- 変更を反映する ---
kubectl apply -f k8s/system/                 # マニフェストを適用（差分だけ反映）
kubectl rollout restart deployment/challenge-api -n ctf-system  # Pod をローリング再起動
kubectl delete pod <pod名> -n ctf-shared     # Pod を消す（Deployment 配下なら自動で再作成される）
```

初学者へのコツ: 何か起きたらまず `kubectl describe pod` と `kubectl get events`。原因（イメージ pull 失敗、リソース不足、CrashLoop 等）はほぼここに書いてあります。

### 3.2 Pod のライフサイクルと STATUS の読み方

`kubectl get pods` の STATUS 列でよく見る値と対処。

| STATUS | 意味 | 典型的な原因と対処 |
|---|---|---|
| `Running` | 正常稼働 | 問題なし |
| `Pending` | スケジュール待ち | リソース不足（CPU/RAM）。`describe` で Events を確認。ノード増強か resource 引き下げ |
| `ContainerCreating` | 起動処理中 | イメージ pull 中。長引くならレジストリ疎通を疑う |
| `ImagePullBackOff` / `ErrImagePull` | イメージ取得失敗 | レジストリ URL / `registries.yaml` の設定ミス、タグ間違い |
| `CrashLoopBackOff` | 起動しては落ちるループ | アプリの起動エラー。`logs --previous` で落ちる理由を確認 |
| `Terminating` | 削除中 | 通常一時的。長引くなら `--force --grace-period=0` |
| `Completed` | 正常終了 | Job など一度きりの処理。チャレンジ Pod で出たら常駐設定を確認 |

### 3.3 チャレンジ（Pod）の運用

CTFbasis では基本、Pod の作成/削除は **API 経由（`runtime` パッケージ）** で行われます。手動 kubectl は「確認」と「緊急対処」に使います。

```bash
# 共通チャレンジ（web_shared/pwn）の稼働確認
kubectl get all -n ctf-shared

# 動的インスタンスの確認（フェーズ2以降、Namespace 単位で存在）
kubectl get ns | grep inst-
kubectl get all -n inst-<user>-<chall>

# 緊急：暴走した動的インスタンスを Namespace ごと消す（中のリソースも一括削除）
kubectl delete ns inst-<user>-<chall>

# 緊急：全動的インスタンスを一掃（管理 API 未実装時のサーバ側手動対処）
kubectl get ns -o name | grep 'inst-' | xargs -r kubectl delete
```

> 「最悪サーバ側で消し去る」運用方針は、この `kubectl delete ns` が実体です。Namespace を消すと Pod/Service/IngressRoute/NetworkPolicy がまとめて片付くので、動的インスタンスを Namespace 単位で分離する設計はこの一括削除のためでもあります。

### 3.4 監視すべきリソースと閾値の勘所

単一 VM 運用なので、リソース枯渇が最大の敵です。

```bash
# ノード全体のリソース使用量（metrics-server 導入時）
kubectl top nodes
kubectl top pods -A --sort-by=memory

# metrics-server が無ければ OS 側で
free -h            # メモリ
df -h              # ディスク（レジストリ/DB/イメージで逼迫しやすい）
docker system df   # k3d の場合のイメージ肥大確認
```

- 各チャレンジのリソースは DB の `resource_cpu`（既定 0.5）/ `resource_memory`（既定 256m）で制限。ばら撒くと VM の RAM を食い尽くすので `MAX_INSTANCES_PER_USER`（既定 3）で上限を効かせる（フェーズ2 で強制実装）
- ディスクは **チャレンジイメージがレジストリに溜まる** のが盲点。定期的に不要イメージを掃除する
- TTL 切れインスタンスの掃除は cleanup worker（フェーズ4）が担う。未実装のうちは手動 `kubectl delete ns` で代替

### 3.5 バックアップ

消えて困るのは 2 つだけです。

```bash
# 1) PostgreSQL（ユーザー・チャレンジ・インスタンス台帳）
kubectl exec -n ctf-system deploy/postgres -- \
  pg_dump -U ctfbasis ctfbasis > backup-$(date +%F).sql

# 2) k3s クラスタ状態（etcd スナップショット。k3s は自動で定期取得もする）
sudo k3s etcd-snapshot save --name manual-$(date +%F)
sudo k3s etcd-snapshot list
```

- チャレンジイメージはレジストリに再 push すれば復元できるので最優先ではない
- `.env`（Secret の元）と `cloudflared` の credentials は別途安全に保管

### 3.6 アップデート運用

```bash
git pull
kubectl apply -f k8s/system/          # 基盤マニフェストの差分反映
kubectl apply -f k8s/shared/
kubectl rollout restart deployment/challenge-api -n ctf-system   # API を無停止ローリング更新
kubectl rollout status deployment/challenge-api -n ctf-system    # 反映完了を待つ
```

- `apply` は宣言的なので、変更のあったリソースだけが更新される（何度流しても安全 = 冪等）
- ローリング再起動は新 Pod が Ready になってから旧 Pod を落とすので、基本無停止

---

## Part 4: トラブルシュート早見表

| 症状 | 最初に見る | よくある原因 |
|---|---|---|
| チャレンジ URL に繋がらない | `kubectl get ingressroute -A`、Traefik ログ | IngressRoute のホスト名ミス、Cloudflare Tunnel 未起動、Traefik エントリポイント未設定 |
| Pod が `ImagePullBackOff` | `kubectl describe pod` | レジストリ URL 誤り、`registries.yaml` 未設定、push 忘れ |
| Pod が `CrashLoopBackOff` | `kubectl logs --previous` | コンテナ側の起動エラー、必要な env 欠落 |
| Pod が `Pending` のまま | `kubectl describe pod`（Events） | CPU/RAM 不足。resource 引き下げか VM 増強 |
| API が k3s を操作できない | API ログ、`KUBECONFIG` | kubeconfig パス誤り、`IN_CLUSTER` 設定不整合、ServiceAccount 権限不足 |
| DNS 名前解決できない | `kubectl get pods -n kube-system \| grep coredns` | CoreDNS 停止、NetworkPolicy で DNS(53/UDP) を塞いでいる |
| 外向き通信ができない（想定通り） | `kubectl get networkpolicy -A` | NetworkPolicy が egress を DNS のみに制限（仕様。必要なら緩める） |
| Traefik 設定が反映されない | `traefik-custom.yaml` の配置先 | `traefik.yaml` を直接編集した（NG）。`HelmChartConfig` で行う |

デバッグの黄金パターン:

```bash
kubectl get pods -n <ns>              # まず状態
kubectl describe pod <pod> -n <ns>    # Events で原因の当たりをつける
kubectl logs <pod> -n <ns> --previous # 落ちているならログ
kubectl get events -n <ns> --sort-by=.lastTimestamp   # 時系列で何が起きたか
```

---

## Part 5: k3s / k8s 学習ロードマップ（この開発を通して）

CTFbasis の実装フェーズと k8s の学習項目を対応させると、手を動かしながら段階的に理解が深まります。

| 実装フェーズ | 触る k8s 概念 | この段階で理解できること |
|---|---|---|
| フェーズ1（MVP / web_shared） | Namespace, Deployment, Service, IngressRoute, `kubectl` 基本 | 宣言的管理、Pod ライフサイクル、Traefik ルーティングの基礎 |
| フェーズ2（動的インスタンス） | Namespace の動的生成/削除、ラベル/セレクタ、reconciliation | client-go による API 操作、使い捨てリソースの隔離設計 |
| フェーズ3（SSH/TCP） | NodePort, Traefik TCP エントリポイント, Secret | L4 公開、ポート割当、認証情報の受け渡し |
| フェーズ4（運用） | CronJob or controller loop, RBAC/ServiceAccount, metrics | 自動クリーンアップ、最小権限、監視 |
| フェーズ5（将来） | NetworkPolicy 詳細, PodSecurity, ResourceQuota | 隔離強化、マルチテナント安全性 |

### 5.1 最初の一歩としておすすめの練習（k3d 上で）

概念を体に入れるため、CTFbasis のコードを触る前に「手動で 1 個の web 問題を公開してみる」と理解が一気に進みます。

```bash
# 1) 適当な web イメージで Deployment を作る
kubectl create deployment demo --image=nginx -n ctf-shared

# 2) Service で内部公開
kubectl expose deployment demo --port=80 -n ctf-shared

# 3) 状態を観察（別ターミナルで watch すると reconciliation が体感できる）
kubectl get pods -n ctf-shared -w

# 4) Pod をわざと消して、自動再作成を観察
kubectl delete pod -l app=demo -n ctf-shared
kubectl get pods -n ctf-shared     # すぐ新しい Pod が湧く = Deployment の力

# 5) 後片付け
kubectl delete deployment demo -n ctf-shared
kubectl delete service demo -n ctf-shared
```

この「消しても勝手に復活する」体験が、Kubernetes の宣言的モデルを理解する一番の近道です。CTFbasis の `runtime` パッケージは、この手動操作を Go の client-go で自動化しているだけ、と捉えると実装も読みやすくなります。

### 5.2 参考にすべき一次情報

- [k3s 公式ドキュメント](https://docs.k3s.io/) — インストール・レジストリ設定・etcd スナップショット
- [k3d 公式](https://k3d.io/) — ローカルクラスタのポートマッピング
- [Kubernetes 公式コンセプト](https://kubernetes.io/docs/concepts/) — Pod/Deployment/Service/Namespace の正確な定義
- [Traefik Kubernetes IngressRoute](https://doc.traefik.io/traefik/routing/providers/kubernetes-crd/) — CTFbasis が使う CRD ルーティング

---

## 付録: よく使うコマンド チートシート

```bash
# クラスタ
kubectl cluster-info
kubectl get nodes -o wide
k3d cluster list                      # (ローカル)
sudo systemctl status k3s             # (本番)

# 全体俯瞰
kubectl get all -A
kubectl get ns
kubectl get pods -A --field-selector=status.phase!=Running   # 不調な Pod だけ

# 調査
kubectl describe pod <pod> -n <ns>
kubectl logs <pod> -n <ns> -f
kubectl get events -n <ns> --sort-by=.lastTimestamp

# 反映・再起動
kubectl apply -f k8s/system/
kubectl rollout restart deployment/<name> -n <ns>
kubectl rollout undo deployment/<name> -n <ns>   # 直前の状態に戻す

# 緊急対処
kubectl delete ns inst-<user>-<chall>            # 動的インスタンス一掃
kubectl delete pod <pod> -n <ns> --force --grace-period=0

# バックアップ
kubectl exec -n ctf-system deploy/postgres -- pg_dump -U ctfbasis ctfbasis > backup.sql
sudo k3s etcd-snapshot save
```

> リソース名（`challenge-api`, `postgres`, `ctf-system` 等）は実装の進捗により変わることがあります。実際の名前は `kubectl get all -A` で確認してから使ってください。
