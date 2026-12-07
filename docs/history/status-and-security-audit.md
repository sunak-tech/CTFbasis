# CTFbasis 現状調査レポート & セキュア k8s 構成に向けた課題・方針まとめ

- **最終調査時点のコミット**: `7849440` (`add: license & fix something`)
- **改訂履歴**:
  - `2026-11-15` 初版作成（実コード調査・5大課題と初期ロードマップ整理）
  - `2026-11-15` ロードマップ精査・改訂（構成図追加、追加懸念 C-1〜C-16、タイプ別プロファイル、Step 0〜5 への再構成）
- **視覚的ダッシュボード版（HTML）**: [architecture-overview.html](architecture-overview.html)

---

## 1. 背景と設計目標

### 1.1 従来の構成（CTFd + `docker.sock` バインド）の課題
従来の CTF 運営基盤では、CTFd（またはそのプラグイン）のコンテナに対してホストの `/var/run/docker.sock` をバインドマウントし、問題インスタンスを `docker run` 相当で動的生成する方式が広く使われてきた。
しかし、この構成には以下の致命的なセキュリティリスクがある：
- **コンテナエスケープ時の全面乗っ取り**: 問題コンテナや運営コンテナの脆弱性を突かれてホスト側の `docker.sock` に到達された場合、攻撃者はホスト上の root 権限と同等の操作（特権コンテナ起動、ホストファイルシステムマウント、他コンテナへの侵入）が可能となり、**スコアサーバー（CTFd）を含む運営基盤全体が乗っ取られる**。
- **フラットなネットワークとリソース競合**: 複数の参加者・問題が同一 Docker ネットワークやホストリソースを共有しやすく、問題間の通信（ピボット攻撃）やフォークボム等による DoS を宣言的に制御しづらい。

### 1.2 CTFbasis が目指すセキュア構成
CTFbasis は上記のリスクを根本から排除するため、以下のアーキテクチャを採用する：
1. **CTFd と問題実行基盤の分離**:
   - CTFd は「スコアボード・フラグ検証・チーム管理」のみを担当し、コンテナ操作権限を一切持たせない。
   - CTFbasis（本システム）が別環境（k3s クラスタ）で問題コンテナの配布・動的生成・TTL 管理を専任し、CTFd とは HMAC-SHA256 署名付きの SSO（`POST /api/auth/sso/ctfd`）のみで疎結合に連携する。
2. **Kubernetes (k3s) による宣言的マルチテナント隔離**:
   - ユーザー専用インスタンスごとに独立した Namespace（`inst-<instanceID>`）を動的生成し、破棄時は Namespace ごと一括削除する。
   - `NetworkPolicy` により、インスタンス間の横方向通信（East-West）や不要な外部通信（Egress）を遮断する。
   - Pod ごとの CPU / メモリ制限および `SecurityContext` により、リソース枯渇や権限昇格・エスケープを防止する。

---

## 2. 現状の開発状況と構成図（実コード調査結果）

> **補足**: `docs/overview.md` や `docs/architecture.md` の一部には初期設計時点の「未実装」表記が残っているが、実際のコードベースは **フェーズ4（フロントエンド・CTFd SSO・TTL 自動削除・管理 API・所有者認可チェック）まで実装が完了** している。

### 2.0 現在のシステム構成図（As-Is）

#### (A) 全体アーキテクチャと通信経路
※ 点線（`-.->`）は `.env.example` / `docs/727deployrecord.md` の記述から推定される実運用上の経路（要確認箇所）。

```mermaid
flowchart LR
    subgraph EXT["外部 / インターネット"]
        P["参加者 (Player)"]
        AU["問題作成者 (Author)"]
        CTFD["CTFd サーバー<br/>(スコアボード・問題文)"]
    end

    CF["Cloudflare Tunnel<br/>(*.BASE_DOMAIN)"]

    subgraph HOST["Challenge Infra サーバー (単一 VM)"]
        WEB["Web フロントエンド<br/>(Next.js App Router)"]
        API["Backend API (Go/Echo :8080)<br/>+ Cleanup Worker<br/>※k8s外で起動中と推定"]
        DOCK["Docker Daemon<br/>(/var/run/docker.sock)"]

        subgraph K3S["k3s (Kubernetes クラスタ)"]
            TR["Traefik v3<br/>(kube-system)"]

            subgraph SYS["Namespace: ctf-system (常駐基盤)"]
                PG["PostgreSQL :5432<br/>(NodePort 31301?)"]
                RD["Redis :6379<br/>(未使用 / NodePort 31243?)"]
                REG["Private Registry :5000<br/>(認証なし・HTTP / NodePort 30429?)"]
            end

            subgraph SH["Namespace: ctf-shared (共有問題)"]
                WS["web_shared Pod<br/>(Deployment + Service + IngressRoute)"]
            end

            subgraph INST["Namespace: inst-&lt;instanceID&gt; (個人専用・動的)"]
                PWN["pwn Pod<br/>(NodePort 30000-31000)"]
                SSH["ssh / boot2root Pod<br/>(NodePort 32000-32767)"]
            end
        end
    end

    CTFD -- "1. 署名付き SSO URL 遷移" --> P
    P -- "2. UI 操作 / SSO 認証" --> WEB
    AU -- "問題作成 / tar アップロード" --> WEB
    WEB -- "REST API (JWT)" --> API

    P -- "HTTPS (web-&lt;id&gt;.BASE_DOMAIN)" --> CF --> TR --> WS
    P -- "TCP 直結 (nc CONNECT_HOST 30xxx)" --> PWN
    P -- "SSH 直結 (ssh ctf@CONNECT_HOST -p 32xxx)" --> SSH

    API -- "client-go (KUBECONFIG)" --> K3S
    API -. "🚨 ImageLoad / Tag / Push<br/>(docker.sock バインド)" .-> DOCK
    DOCK -. "image push" .-> REG
    API -. "pgxpool 接続" .-> PG
    SSH -- "POST /internal/instances/:id/credentials<br/>(X-Internal-Token)" --> API
```

#### (B) Namespace 隔離と NetworkPolicy の現状（赤線がセキュリティ上の穴）

```mermaid
flowchart TB
    subgraph KS["kube-system"]
        TR["Traefik Ingress"]
        DNS["CoreDNS (:53 UDP/TCP)"]
    end

    subgraph SYS["ctf-system (⚠️ Ingress NetworkPolicy なし)"]
        API_SVC["challenge-api (:8080想定)"]
        PG["PostgreSQL (:5432)"]
        REG["Private Registry (:5000)<br/>🚨 認証なし・全問題イメージ格納"]
        RD["Redis (:6379)"]
    end

    subgraph SH["ctf-shared (web_shared)"]
        WSPOD["chall-&lt;id&gt; Pod"]
    end

    subgraph PWNNS["inst-&lt;id&gt; (pwn)"]
        PWNPOD["challenge Pod (pwn)"]
    end

    subgraph SSHNS["inst-&lt;id&gt; (ssh / boot2root)"]
        SSHPOD["challenge Pod (ssh)"]
    end

    TR -- "HTTP Ingress 許可" --> WSPOD
    WSPOD -- "Egress: DNS(:53) のみ" --> DNS

    PWNPOD -- "Egress: DNS(:53) のみ" --> DNS

    SSHPOD -- "Egress: DNS(:53)" --> DNS
    SSHPOD -- "意図した通信: 資格情報登録" --> API_SVC
    SSHPOD -. "🚨 課題②: ctf-system 全ポート許可のため<br/>SSH コンテナ内から Registry 全イメージ Pull 可能!" .-> REG
    SSHPOD -. "🚨 課題②: DB ポートへも到達可能!" .-> PG
```

---

### 2.1 コンポーネント別実装ステータス一覧

| レイヤー / 機能 | 実装状態 | 該当ファイル | 備考 |
|---|---|---|---|
| **認証 (JWT)** | ✅ 実装済 | `api/internal/auth/jwt.go`<br>`api/internal/handler/auth.go` | Access Token (`user_id`, `role`) + Refresh Token (7日、DBから最新role再取得)。`alg:none` 対策・ユーザー列挙対策済 |
| **自己登録 & ロール昇格** | ✅ 実装済 | `api/internal/handler/auth.go`<br>`api/internal/handler/admin.go` | `POST /api/auth/register` で `player` 作成、`PATCH /api/admin/users/:id/role` で `author` / `admin` へ昇格 |
| **CTFd SSO 受け口** | ✅ 実装済 | `api/internal/handler/auth.go`<br>`web/src/app/sso/sso-handler.tsx` | `POST /api/auth/sso/ctfd` で HMAC-SHA256 署名・タイムスタンプ許容窓（既定120秒）を検証し自動ユーザー作成（※CTFd側プラグイン本体は別リポジトリ） |
| **Challenge CRUD** | ⚠️ 認可不備あり | `api/internal/service/challenge.go`<br>`api/internal/handler/challenges.go` | 作成・一覧・詳細・更新・削除・公開(`publish`)・非公開化(`unpublish`)。所有者 `author_id` / `admin` チェックはあるが、**新規作成(`POST /api/challenges`)にロール制限が無く `player` でも問題作成〜公開まで可能**（§5 C-1 参照） |
| **Artifact アップロード** | ⚠️ 要改修 | `api/internal/service/challenge.go` | `docker save` した tar を受け取り Private Registry へ push する機能は動作するが、**内部で `/var/run/docker.sock`（Docker Client）に依存している**（§3.1 参照） |
| **Runtime: `web_shared`** | ✅ 実装済 | `api/internal/runtime/k8s/driver.go` | Publish 時に `ctf-shared` Namespace へ Deployment + ClusterIP Service + NetworkPolicy + Traefik `IngressRoute` (`https://web-<id>.<BASE_DOMAIN>`) を作成 |
| **Runtime: `pwn`** | ✅ 実装済 | `api/internal/runtime/k8s/driver.go` | Spawn 時に `inst-<instanceID>` Namespace + Deployment + NodePort Service (`30000-31000`) + NetworkPolicy を作成 |
| **Runtime: `ssh` / `boot2root`** | ✅ 実装済 | `api/internal/runtime/k8s/driver.go`<br>`challenge-base-images/ssh-base/` | Spawn 時に `inst-<instanceID>` Namespace + NodePort (`32000-32767`) を作成。コンテナ起動時に `entrypoint.sh` がパスワード生成＆内部 API へ通知し、初回 `GET /api/instances/:id` 時のみ平文パスワードを返して NULL 化 |
| **Runtime: `web_private`** | ❌ 未実装 | `api/internal/runtime/driver.go`<br>`api/internal/runtime/k8s/driver.go` | ユーザー専用 Web インスタンス。`driver.Spawn` に分岐が無く `ErrNotImplemented` を返す。定数名の不一致もあり（§3.4 参照） |
| **TTL Cleanup Worker** | ✅ 実装済 | `api/internal/worker/cleanup.go`<br>`api/internal/service/instance.go` | `CLEANUP_INTERVAL_SECONDS`（既定60秒）間隔で `ListExpiredInstances` を実行し、k8s リソース削除・ポート解放・`terminated` 更新を自動実行 |
| **同時起動数制限** | ✅ 実装済 | `api/internal/service/instance.go` | `CountActiveInstancesByUser` と `MAX_INSTANCES_PER_USER`（既定3）による上限チェック済 |
| **Admin API** | ✅ 実装済 | `api/internal/handler/admin.go`<br>`api/internal/router/router.go` | `RequireRole("admin")` ミドルウェア保護下で全インスタンス一覧・ユーザー一覧・ロール変更・手動クリーンアップ・統計取得が可能 |
| **Web フロントエンド** | ✅ 実装済 | `web/src/app/` | Next.js (App Router)。参加者向け画面（`/challenges`, `/instances`, `/sso`）と問題作成者向け画面（`/author/challenges/*`）が実装済（※`/admin` 管理画面 UI は未作成） |

### 2.2 API エンドポイント実装・認可状況一覧

| Method | Path | 認証 / 認可 | 状態 | 概要・監査メモ |
|---|---|---|---|---|
| GET | `/health` | 不要 | ✅ | ヘルスチェック |
| POST | `/api/auth/login` | 不要 | ✅ | ログイン・JWT ペア発行 |
| POST | `/api/auth/refresh` | 不要 | ✅ | トークンリフレッシュ |
| POST | `/api/auth/register` | 不要 | ✅ | `player` アカウント新規登録（※レート制限・無効化フラグは未実装） |
| POST | `/api/auth/sso/ctfd` | HMAC 署名検証 | ✅ | CTFd SSO ログイン・自動アカウントプロビジョニング |
| GET | `/api/challenges` | JWT | ✅ | 公開済み（`published=true`）チャレンジ一覧 |
| POST | `/api/challenges` | JWT (**ロール制限なし**) | 🚨 Critical | **誰でも（`player` でも）問題を作成でき、その問題の `author_id` になれる（C-1）** |
| GET | `/api/challenges/:id` | JWT | ✅ | チャレンジ詳細（未公開は作者本人または `admin` のみ取得可） |
| PATCH | `/api/challenges/:id` | JWT (`author_id` or `admin`) | ⚠️ | 所有者チェックはあるが、C-1 により `player` が自作問題の CPU/メモリ上限を自由に引き上げ可能 |
| DELETE | `/api/challenges/:id` | JWT (`author_id` or `admin`) | ✅ | 紐づく稼働インスタンスを全て破棄・削除した上でチャレンジを削除 |
| POST | `/api/challenges/:id/artifact` | JWT (`author_id` or `admin`) | 🚨 Critical | C-1 と組み合わさると **`player` が任意の Docker tar をホストの `docker.sock` に load させられる** |
| POST | `/api/challenges/:id/publish` | JWT (`author_id` or `admin`) | 🚨 Critical | C-1 と組み合わさると **`player` が任意コンテナを `ctf-shared` にデプロイし外部公開できる** |
| POST | `/api/challenges/:id/unpublish` | JWT (`author_id` or `admin`) | ✅ | 非公開化（`web_shared` の場合は共有デプロイを削除） |
| POST | `/api/challenges/:id/instances` | JWT | ✅ | 個人専用インスタンスの起動（`web_shared` は拒否、既存アクティブがあれば冪等に返却） |
| GET | `/api/instances/:id` | JWT (所有者のみ) | ✅ | インスタンス状態・接続情報の取得（SSH パスワード初回消費） |
| POST | `/api/instances/:id/restart` | JWT (所有者のみ) | ✅ | Pod のローリング再起動 |
| DELETE | `/api/instances/:id` | JWT (所有者のみ) | ✅ | インスタンス破棄（Namespace 削除＋NodePort 解放） |
| GET | `/api/admin/instances` | JWT (`admin` ロール必須) | ✅ | 全ユーザーのインスタンス一覧 |
| GET | `/api/admin/users` | JWT (`admin` ロール必須) | ✅ | 全ユーザー一覧（パスワードハッシュ除外済） |
| PATCH | `/api/admin/users/:id/role` | JWT (`admin` ロール必須) | ✅ | ユーザーのロール変更 (`player` / `author` / `admin`) |
| POST | `/api/admin/cleanup` | JWT (`admin` ロール必須) | ✅ | 期限切れインスタンスの即時クリーンアップ実行 |
| GET | `/api/admin/stats` | JWT (`admin` ロール必須) | ✅ | ユーザー数・問題数・稼働インスタンス統計 |
| POST | `/internal/instances/:id/credentials` | `X-Internal-Token` | ⚠️ | SSH 動的パスワード登録。全インスタンス共通トークンが環境変数で渡されている（C-5） |

---

## 3. 「セキュアな k8s 構成」に向けた 5 大課題と精査後の解決方針

### 3.1 課題①【最重要】`UploadArtifact` が依然として `/var/run/docker.sock` に依存している
- **現状の実装**:
  `api/internal/service/challenge.go` (L220-257) の `UploadArtifact` は、アップロードされた tar アーカイブを Private Registry へ登録するために `github.com/docker/docker/client` を使用し、`ImageLoad` → `ImageTag` → `ImagePush` を実行している。そのため、`docs/727deployrecord.md` に記録されている通り、**API サーバーのコンテナにホストの `/var/run/docker.sock` をマウントする運用**になっている。
- **問題点**:
  1. 万一 API サーバー（または tar 展開処理等）に脆弱性があった場合、あるいは悪意ある問題作成者が細工を行った場合、`/var/run/docker.sock` を通じてホスト OS ごと乗っ取られるリスクが残存している。
  2. k3s は本来 `containerd` で動作するため、問題実行には Docker デーモンが不要であるにもかかわらず、`UploadArtifact` のためだけにホスト上で Docker デーモンを稼働させる必要が生じている。
- **解決方針（精査による補足あり）**:
  - Go 製のコンテナイメージ操作ライブラリ **`github.com/google/go-containerregistry`**（`pkg/v1/tarball` および `pkg/v1/remote`）に置き換える。これにより、**Docker デーモン（`docker.sock`）を一切介さず、Go プロセス内で tar ファイルから直接 Private Registry の HTTP API (`registry:5000`) へイメージを Push できる**。
  - **【追記】移行時の必須実装事項**:
    1. **イメージ参照の Digest 固定（C-7 対策）**: 現状は `<registry>/<challengeID>:latest` タグと `PullIfNotPresent` を使っているため、問題を再アップロードしても k3s ノード上の古いキャッシュイメージが使われ続ける。Push 時に得られた `@sha256:<digest>`（または `<challengeID>:<compose_hash>` タグ）を DB の `challenges.image` に保存する。
    2. **アップロードサイズ上限の強制（C-8 対策）**: `http.MaxBytesReader` または Echo の `BodyLimit` ミドルウェアで tar アップロードサイズ上限（例: 512MB〜1GB）を設定し、ディスク枯渇 DoS を防ぐ。
    3. **HTTP レジストリ対応**: クラスタ内の `registry:5000` は HTTP のため、`go-containerregistry/pkg/name` の `name.Insecure` オプションを指定する。

### 3.2 課題②【重大】SSH / Boot2Root コンテナから Private Registry と PostgreSQL に直接アクセスできる
- **現状の実装**:
  `api/internal/runtime/k8s/driver.go` (L541-570) の `reconcileSSHNetworkPolicy` では、SSH コンテナの `entrypoint.sh` が内部 API（`/internal/instances/:id/credentials`）を呼べるようにするため、`ctf-system` Namespace への Egress を許可している。しかし、**PodSelector もポート番号も指定せず `ctf-system` Namespace 全体への通信を許可**している。
- **問題点**:
  `ctf-system` Namespace には、**認証なしの Private Registry (`registry:5000`)** や **PostgreSQL (`postgres:5432`)**、**Redis (`redis:6379`)** が同居している。
  そのため、参加者が SSH / Boot2Root 問題のコンテナにログインした後、コンテナ内から `curl http://registry.ctf-system.svc.cluster.local:5000/v2/_catalog` 等を実行すると、**他の全問題のコンテナイメージ（フラグが含まれるレイヤー）を自由にダウンロードできてしまう**。
- **解決方針（精査による補足あり）**:
  1. **【前提条件】API サーバーのクラスタ内配置（C-3）**: `PodSelector: {"app": "challenge-api"}` で Egress を絞るには、`challenge-api` 自身が `ctf-system` Namespace 内の Pod（または Endpoint）として稼働している必要がある（先にクラスタ内デプロイを整備する）。
  2. `reconcileSSHNetworkPolicy` の Egress ルールに `PodSelector: {"app": "challenge-api"}` とポート `8080`（TCP）を明示し、`challenge-api` 以外の Pod への通信を禁止する。
  3. 防御を二重化するため、`ctf-system` 側にも `NetworkPolicy` を追加し、`postgres` / `registry` / `redis` への Ingress を `challenge-api` からのみに制限する。
  4. 併せて `k8s/shared/networkpolicy.yaml` の DNS Egress ルールに `TCP/53` が抜けている点（C-14）も修正する。

### 3.3 課題③【高】チャレンジ Pod のハードニング不足とタイプ別プロファイルの必要性
- **現状の実装**:
  `api/internal/runtime/k8s/driver.go` の `reconcileDeployment` (L371-413) は Go の構造体を直接組み立てており、`AutomountServiceAccountToken`（デフォルト `true` でトークンが自動マウントされる）、`SecurityContext`、`ephemeral-storage` 上限がいずれも未設定となっている。
- **解決方針（精査による重要補足：一律 Capabilities Drop は不可）**:
  `pwn`（xinetd が root で起動し `ctf` ユーザーへ `setuid` する）、`ssh`（sshd が `chroot` / `setuid` し、`entrypoint.sh` が `chpasswd` で `/etc/shadow` を書き換える）、`boot2root`（SUID バイナリによる root 奪取そのものが出題意図）では、**一律に `runAsNonRoot: true` や `allowPrivilegeEscalation: false`、` capabilities: drop: ["ALL"]` を適用すると問題コンテナが動作しなくなる（C-11）**。
  したがって、`ChallengeType` ごとに以下のセキュリティプロファイルを適用する設計とする：

| チャレンジタイプ | 実行ユーザー | Capabilities (`drop: ["ALL"]` 後の `add`) | `allowPrivilegeEscalation` | 備考 |
|---|---|---|---|---|
| `web_shared` / `web_private` | 任意（イメージ依存） | 追加なし（全 Drop ※80番ポート等を bind する場合は `NET_BIND_SERVICE` のみ許可） | `false` | 最も厳格に制限可能 |
| `pwn` (`pwn-base`) | root 起動 → xinetd が `ctf` へ降格 | `SETUID`, `SETGID`, `NET_BIND_SERVICE` | `false` | バイナリ実行自体は `ctf` 権限 |
| `ssh` (`ssh-base`) | root (sshd) | `SETUID`, `SETGID`, `SYS_CHROOT`, `CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `AUDIT_WRITE`, `KILL`, `NET_BIND_SERVICE` | `false`（SUID 問でない場合）または `true` | `chpasswd` と `sshd` の動作に必須 |
| `boot2root` | root (sshd) | `ssh` と同じ | **`true`（必須）** | SUID 等による root 昇格が出題意図のため、Seccomp + 非 Privileged + ネットワーク隔離（+ 将来的に gVisor / UserNS）で守る |

  **全タイプ共通で必ず適用する設定**:
  - `AutomountServiceAccountToken: false`
  - `EnableServiceLinks: false`（同じ Namespace 内の Service 環境変数注入を防止）
  - `Privileged: false`, `HostNetwork: false`, `HostPID: false`, `HostIPC: false`
  - `SeccompProfile: RuntimeDefault`
  - `Resources.Limits["ephemeral-storage"]`（例: `1Gi`）の付与、および kubelet の `--pod-max-pids`（例: `256`〜`512`）によるフォークボム防止

### 3.4 課題④【中】`web_private`（個人専用 Web 問題）の未実装と型名の不一致
- **現状の実装**:
  DB マイグレーション (`00001_init.sql` L21) とフロントエンド (`web/src/lib/types.ts` L20) では `"web_private"` だが、`api/internal/runtime/driver.go` (L9) では `TypeWebPerUser = "web_per_user"` と定義されており、さらに `k8s/driver.go` の `Spawn()` に分岐が無い。
- **解決方針**:
  1. `runtime.TypeWebPerUser` を `TypeWebPrivate = "web_private"` に統一し、`isPerUserNamespaceType` に `TypeWebPrivate` を含める。
  2. `k8s/driver.go` に `spawnWebPrivate` を実装し、`inst-<instanceID>` Namespace に Deployment + ClusterIP Service + NetworkPolicy（`kube-system` の Traefik からの Ingress のみ許可、Egress は DNS のみ）+ Traefik `IngressRoute` (`https://inst-<instanceID>.<BASE_DOMAIN>`) を生成する。

### 3.5 課題⑤【中】API / Web の k8s マニフェスト不在と RBAC・Admission ガードレール
- **現状の実装**:
  `k8s/system/` に `challenge-api` と `web` のマニフェストが無く、RBAC も定義されていない。
- **解決方針（精査による補足：RBAC だけでは不十分）**:
  - `challenge-api` 用の `ServiceAccount` と最小権限 `ClusterRole` を定義する。
  - **【追記】RBAC の限界と Admission による多層防御（C-12）**:
    動的 Namespace (`inst-*`) を作成してその中に Deployment を作成するには、Kubernetes RBAC の仕様上、ClusterRole で `deployments` の `create` 権限を持たせる必要がある。しかし ClusterRole で `deployments create` を持つと、API が侵害された際に `kube-system` 等に特権 Pod を作れてしまう。
    これを防ぐため、Kubernetes v1.30+ 標準の **`ValidatingAdmissionPolicy`（CEL 式）** をクラスタに適用し、以下を API Server レベルで強制する：
    1. `challenge-api` ServiceAccount は `ctf-shared` または `inst-` プレフィックスの Namespace 以外にワークロードを作成・変更できない。
    2. `inst-*` / `ctf-shared` Namespace 内の Pod は `privileged: true` や `hostNetwork: true`、`hostPath` ボリュームを絶対に持てない（Pod Security Admission `baseline` ラベルの自動付与と併用）。

---

## 4. 精査後の開発ロードマップ（Step 0 〜 Step 5）

依存関係（特に「API のクラスタ内配置」が「NetworkPolicy 厳格化」の前提になる点）と、新たに判明した認可バグ（C-1）を踏まえ、以下の **Step 0 〜 Step 5** の順序に再構成した。

```mermaid
flowchart TD
    S0["🚨 Step 0: 即時対応 (ホットフィックス)<br/>・Challenge 作成/変更 API のロール制限 (C-1)<br/>・自己登録の ON/OFF 制御<br/>・NodePort 露出/ポート重複の解消 (C-4)<br/>・InternalToken の定数時間比較"]
    S1["Step 1: 基盤配置の正常化 & docker.sock 完全撤廃<br/>・UploadArtifact の go-containerregistry 化 + Digest固定 (課題①, C-7, C-8)<br/>・k8s/system/api.yaml & web.yaml 整備（クラスタ内稼働化）<br/>・最小権限 RBAC + ValidatingAdmissionPolicy ガードレール (課題⑤, C-12)<br/>・不要な Docker Driver 雛形の廃止"]
    S2["Step 2: ネットワーク・Pod 隔離の穴埋め<br/>・SSH Egress を challenge-api:8080 のみに制限 (課題②)<br/>・ctf-system 側 Ingress NetworkPolicy 追加<br/>・タイプ別 SecurityContext + SAトークン無効化 + storage/PID制限 (課題③, C-11)<br/>・インスタンス別 HMAC InternalToken 化 (C-5)<br/>・孤児 Namespace / terminating 滞留の Reconciler (C-6)"]
    S3["Step 3: web_private（個人専用 Web）の実装<br/>・TypeWebPrivate 定数統一 (課題④)<br/>・spawnWebPrivate 実装 (inst-&lt;id&gt; NS + IngressRoute)"]
    S4["Step 4: 運用性・耐DoS・UI 強化<br/>・レート制限 / クラスタ全体の総インスタンス数上限 (C-10)<br/>・Admin 管理画面 UI (/admin)<br/>・CTFd SSO プラグイン & nonce リプレイ防止<br/>・JSON レスポンス DTO 整備"]
    S5["Step 5: 高度なカーネル隔離（任意・将来拡張）<br/>・gVisor (runsc) RuntimeClass / User Namespaces 導入<br/>・チャレンジタイプ別の RuntimeClass 選択"]

    S0 --> S1 --> S2 --> S3 --> S4 --> S5
```

### Step 0: 即時対応（コード量が少なく、致命的リスクを直ちに塞ぐ修正）
1. **Challenge 作成・変更 API のロール制限（C-1 対策）**:
   - `api/internal/middleware/role.go` に複数ロールを許容する `RequireAnyRole("author", "admin")` を追加し、`POST /api/challenges`・`PATCH /api/challenges/:id`・`DELETE /api/challenges/:id`・`POST /api/challenges/:id/artifact`・`POST /api/challenges/:id/publish`・`POST /api/challenges/:id/unpublish` に適用する。
2. **オープン自己登録の有効/無効設定**:
   - CTFd SSO 連携で運用する本番環境で第三者が勝手にローカルアカウントを量産できないよう、`ALLOW_SELF_REGISTER` 環境変数（デフォルト `true`、本番は `false` 可）を追加する。
3. **NodePort 露出・ポート範囲重複の整理（C-4 対策）**:
   - `k8s/traefik/traefik-custom.yaml` の未使用エントリポイント（`30000` / `32000`）が動的 NodePort の先頭ポートと衝突するため削除する。
   - Postgres / Redis / Registry を NodePort でホスト外へ露出させている場合は ClusterIP に戻す（またはファイアウォールで遮断し、`TCP_PORT_RANGE` 30000-31000 と重複しないポートへ移動する）。
4. **`InternalToken` ミドルウェアの定数時間比較**:
   - `api/internal/middleware/internal.go` の文字列比較を `subtle.ConstantTimeCompare` に変更する。

### Step 1: 基盤配置の正常化 & `docker.sock` 完全撤廃
1. **`UploadArtifact` の `docker.sock` レス化（課題①・C-7・C-8）**:
   - `google/go-containerregistry` を用いて tar から直接 `registry:5000` へ HTTP Push し、`github.com/docker/docker/client` と `/var/run/docker.sock` マウントを完全撤廃する。
   - イメージタグを Digest（または `compose_hash`）で一意化し、再アップロード時のキャッシュ不整合（C-7）を解消する。
   - マルチパートアップロードのボディサイズ上限を設定する（C-8）。
2. **`challenge-api` / `web` のクラスタ内デプロイマニフェスト作成（課題⑤・C-3）**:
   - `k8s/system/api.yaml` と `k8s/system/web.yaml` を作成し、API がクラスタ内の `ctf-system` Namespace で `app: challenge-api` として稼働する構成を確立する。
   - `k8s/system/postgres.yaml` の Secret キー名（`db`/`user`/`password`）と `config.go` の環境変数名（`POSTGRES_*`）の不整合（C-15）を統一する。
3. **最小権限 RBAC + `ValidatingAdmissionPolicy` ガードレール（課題⑤・C-12）**:
   - `challenge-api` 用 ServiceAccount / ClusterRole に加え、`ctf-system` や `kube-system` へのワークロード作成や特権 Pod 作成を拒否する `ValidatingAdmissionPolicy` を定義する。
4. **`runtime/docker` 雛形の廃止**:
   - セキュア k8s 構成と相反する `api/internal/runtime/docker/` と `router.go` のフォールバック TODO を削除し、シンプルに保つ。

### Step 2: ネットワーク・Pod 隔離の穴埋めとトークン・リーク対策
1. **NetworkPolicy の厳格化（課題②・C-14）**:
   - `reconcileSSHNetworkPolicy` の Egress を `ctf-system` 内の `app: challenge-api`（ポート `8080`）のみに制限する。
   - `k8s/system/networkpolicy.yaml` を新設し、`postgres` / `registry` / `redis` への他 Namespace からの Ingress を遮断する。
   - `k8s/shared/networkpolicy.yaml` の DNS ルールに `TCP/53` を追加する。
2. **タイプ別 Pod セキュリティプロファイルとリソース保護（課題③・C-11）**:
   - §3.3 の表に基づき、`AutomountServiceAccountToken: false`、`EnableServiceLinks: false`、`SeccompProfile: RuntimeDefault`、タイプ別 Capabilities、`ephemeral-storage` 上限を `reconcileDeployment` に実装する。
3. **インスタンス固有の内部 API トークン化（C-5 対策）**:
   - 全インスタンス共通の `INTERNAL_API_TOKEN` をコンテナに渡すのをやめ、`HMAC-SHA256(InternalAPIToken, instanceID)` から派生させた**そのインスタンス専用のトークン**を渡すように変更する（万一コンテナ内でトークンを抜かれても、他のインスタンスの SSH パスワードを上書きできないようにする）。
4. **`terminating` 滞留・孤児 Namespace の自己修復（C-6 対策）**:
   - `ListExpiredInstances` が `terminating` 状態で一定時間以上止まっている行も再試行対象に含めるように修正し、k8s 側の孤児 `inst-*` Namespace も掃除できるようにする。

### Step 3: `web_private`（個人専用 Web インスタンス）の実装
1. `api/internal/runtime/driver.go` の `TypeWebPerUser` を `TypeWebPrivate = "web_private"` に修正する。
2. `api/internal/runtime/k8s/driver.go` に `spawnWebPrivate` を実装し、`inst-<instanceID>` Namespace + Deployment + ClusterIP Service + NetworkPolicy + Traefik `IngressRoute` (`https://inst-<instanceID>.<BASE_DOMAIN>`) を構成する。
3. 動作確認テスト（`client-go/kubernetes/fake` を用いたユニットテスト）を追加する。

### Step 4: 運用性・耐 DoS・UI 強化
1. **レート制限とクラスタ全体の上限（C-10 対策）**:
   - `/api/auth/*` および `POST /api/challenges/:id/instances` にレート制限を追加し、クラスタ全体の最大同時インスタンス数（`MAX_TOTAL_INSTANCES`）上限を設ける。
2. **Admin 管理画面 UI (`/admin`)**:
   - 稼働中インスタンスの監視・強制破棄、ユーザーのロール変更、統計確認をブラウザから行える画面を `web/` に追加する。
3. **CTFd SSO リプレイ対策 & DTO 整備**:
   - SSO の nonce 検証追加、および `sql.Null*` がそのまま JSON に露出している問題の解消。

### Step 5: 高度なカーネル隔離（任意・将来拡張）
- カーネル脆弱性を突くコンテナエスケープに対する多層防御として、k3s への **gVisor (`runsc`)** RuntimeClass の導入や Kubernetes User Namespaces (`hostUsers: false`) の有効化を検証し、問題タイプに応じて `RuntimeClassName` を切り替えられるようにする。

---

## 5. 精査で新たに特定された懸念点一覧（C-1 〜 C-16）

| ID | 深刻度 | 懸念事項 | 該当箇所 | 対応 Step |
|---|---|---|---|---|
| **C-1** | 🚨 **Critical** | **`player` ロールが問題作成・tar アップロード・公開まで実行可能**。`POST /api/challenges` にロール制限が無く、作成した自分が `author_id` になるため、後続の所有者チェック（`authorizeChallengeOwner`）を全て通過してしまう。 | `api/internal/router/router.go` L77-85<br>`api/internal/service/challenge.go` L66-75 | Step 0 |
| **C-2** | 低 (非公開リポジトリ) | `.env.example` / `.docker.env.example` に実運用時の値とみられるトークン・DBパスワードが記載されている。個人用・非公開リポジトリのため即時漏洩リスクは無いが、将来リポジトリを公開・共有する際や本番環境構築時には別値への差し替えが必須。 | `.env.example`<br>`.docker.env.example` | Step 0 |
| **C-3** | 🚨 **Critical** | **API がクラスタ外で動作し、admin 権限の kubeconfig と `docker.sock` を保持している構成上のリスク**。また API がクラスタ外にある場合、`ctf-system` の `challenge-api` Service が存在せず、SSH コンテナからの内部 API コールバックや NetworkPolicy の PodSelector 指定が機能しない可能性がある（要確認）。 | `api/internal/config/config.go` L76-88<br>`docs/727deployrecord.md` L6-7 | Step 1 |
| **C-4** | **高** | **NodePort のポート範囲重複と露出**。① `.env.example` で Registry が `30429` を使っており、`TCP_PORT_RANGE` (`30000-31000`) と衝突する。② `traefik-custom.yaml` が `30000` / `32000` を占有しており、pwn / ssh の最初の割当ポートと衝突する。 | `.env.example` L29<br>`k8s/traefik/traefik-custom.yaml` L11-21 | Step 0 |
| **C-5** | **高** | **全インスタンス共通の `INTERNAL_API_TOKEN` が SSH / Boot2Root コンテナの環境変数に平文注入されている**。参加者がコンテナ内で環境変数を読むと、他人の `instance_id` に対して `/internal/instances/:id/credentials` を叩くことが可能。 | `api/internal/service/instance.go` L158-162 | Step 2 |
| **C-6** | **高** | **`driver.Destroy` が一時的エラーで失敗すると `phase = 'terminating'` のまま永久に残留する**。`ListExpiredInstances` は `phase NOT IN ('terminating', 'terminated')` で検索するため二度と再試行されず、Namespace と NodePort がリークし、さらにユーザーの同時起動数枠（`CountActiveInstancesByUser`）も回復するが k8s リソースが残り続ける。 | `api/internal/service/instance.go` L263-278<br>`api/db/queries/instances.sql` L57-60 | Step 2 |
| **C-7** | 中 | **イメージタグが `:latest` 固定かつ `PullIfNotPresent`**。問題作成者が修正版 tar を再アップロードしても、k3s ノード上にキャッシュがあると古いイメージのまま起動する。 | `api/internal/service/challenge.go` L378-380<br>`api/internal/runtime/k8s/driver.go` L405 | Step 1 |
| **C-8** | 中 | **アーティファクトアップロードのボディサイズ上限が無い**。`ParseMultipartForm(32 << 20)` はメモリバッファ上限であり、超過分は一時ファイルに無制限に書き出されるためディスク枯渇 DoS が可能。 | `api/internal/handler/challenges.go` L114 | Step 1 |
| **C-9** | 中 | **per-user `pwn` インスタンスの NodePort に認証が無い**。`30000-31000` をポートスキャンすると他プレイヤーが起動した `pwn` インスタンスに接続・干渉できる（仕様として許容するか要判断）。 | `api/internal/runtime/k8s/driver.go` L446-465 | §6 要判断 |
| **C-10** | 中 | **アカウント登録・インスタンス起動のレート制限とクラスタ全体の上限が未実装**。複数アカウント作成によるリソース枯渇や、PIDs 制限なしによるフォークボムのリスク。 | `api/internal/handler/auth.go` L71-104 | Step 2, 4 |
| **C-11** | 中 | **一律の `SecurityContext` ハードニングは `ssh` / `pwn` / `boot2root` を破壊する**。xinetd / sshd / chpasswd / SUID バイナリの動作要件に合わせたタイプ別プロファイル（§3.3）が必須。 | `challenge-base-images/ssh-base/`<br>`challenge-base-images/pwn-base/` | Step 2 |
| **C-12** | 中 | **RBAC の最小権限化だけでは API 侵害時の特権 Pod 作成を防げない**。`ValidatingAdmissionPolicy` と Pod Security Admission の併用が必要（§3.5）。 | `k8s/system/` | Step 1 |
| **C-13** | 中 | **運営フロントエンドと問題サブドメインの同一親ドメイン共有リスク**。フロントエンドは JWT を `localStorage` に保存している。Cookie 汚染やサブドメイン乗っ取りの影響を避けるため、問題公開用ドメイン（`BASE_DOMAIN`）は運営 UI ドメインと分離することを推奨。 | `web/src/lib/auth.ts` L34-37 | §6 要判断 |
| **C-14** | 低 | **`k8s/shared/networkpolicy.yaml` の DNS 許可が UDP/53 のみで TCP/53 が欠落**。また `web_shared` の `IngressRoute` が `entryPoints: ["websecure"]` のみとなっており、Cloudflare Tunnel (`http://localhost:80` = `web` entrypoint) 経由の場合と整合しているか確認が必要。 | `k8s/shared/networkpolicy.yaml` L23-24<br>`api/internal/runtime/k8s/driver.go` L598 | Step 2 |
| **C-15** | 低 | **設定キー名・ドキュメントの不整合**。`postgres.yaml` の Secret キー名（`db`, `user`, `password`）と Go 側の環境変数名（`POSTGRES_DB` 等）が不一致。また `k8s/templates/*.yaml` は実際には Go コードから参照されていない。 | `k8s/system/postgres.yaml` L19-35<br>`api/internal/config/config.go` L62-66 | Step 1 |
| **C-16** | 低 | **k8s Driver の自動テスト・セキュリティ回帰テストが無い**。NetworkPolicy や SecurityContext の設定漏れを CI で検知できるよう、`client-go` の fake clientset を用いたユニットテスト追加が望ましい。 | `api/internal/runtime/k8s/` | 横断 |

---

## 6. 今後の方針決定に向けた判断事項（Decision Log）

実装フェーズを進めるにあたり、運営方針として決めておくべき設計判断：

1. **コンテナ隔離の強度（Step 2 / Step 5）**:
   - まずは k3s 標準の `runc` + タイプ別 `SecurityContext` + `NetworkPolicy`（Step 2）で固め、カーネルエスケープ対策の **gVisor (`runsc`)** は Step 5 として段階的に導入するか？
2. **`pwn` チャレンジの公開方式（C-9）**:
   - 現行の「ユーザーごとに専用 Pod + NodePort（認証なし、ポート番号のみ秘匿）」を維持するか、あるいは `pwn` は xinetd でプロセス分離されるため `web_shared` と同様に「1問題につき1つの共有 Deployment + 固定 NodePort」にするか？
3. **ドメイン分離方針（C-13）**:
   - 管理・ポータル画面（`web/`）のドメインと、問題インスタンス用の `BASE_DOMAIN` を別ドメイン（または互いに Cookie が漏れない構成）として運用するか？
4. **アカウント登録方式（Step 0 / Step 4）**:
   - 本番大会時は CTFd SSO（`/api/auth/sso/ctfd`）のみを有効にし、直接の `/api/auth/register` は設定で無効化できるようにするか？
