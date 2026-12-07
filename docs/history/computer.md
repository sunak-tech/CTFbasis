# CTFbasis 実装仕様書

> ⚠️ **[2026-11-15 注記] 本書はフェーズ1着手前に作成された v1.0 仕様書です（履歴保持のため残しています）。**
> 本書で「未実装」「既知の課題」とされている項目の大半（`pwn` / `ssh` / `boot2root` の k8s driver、NodePort 割当、SSH 認証情報登録・初回消費、TTL cleanup worker、Admin API、Challenge 所有者チェック、削除時の先行インスタンス破棄、Next.js フロントエンド、CTFd SSO 受け口）は**すでに実装済み**です。
> 一方、§11 に記載の `automountServiceAccountToken: false` は現在の `k8s/driver.go` に未反映です。最新の実装状況とセキュリティ課題は [status-and-security-audit.md](status-and-security-audit.md) および [architecture-overview.html](architecture-overview.html) を参照してください。

独立型 CTF チャレンジ配布・インスタンス管理基盤

- 対象リポジトリ: [sunak-tech/CTFbasis (premain)](https://github.com/sunak-tech/CTFbasis/tree/premain)
- 版: v1.0（実装計画・フル仕様）
- 対象読者: 実装者本人 / AI コーディングエージェント / ソフトウェア工学レビュー
- 目的: 現状のコードベースを正確に反映したうえで、MVP から動的インスタンスまでを段階的に実装できる「そのまま指示に落とせる」仕様書とする

> この仕様書は premain ブランチの実際のソースコードを読み取って作成しています。「実装済み」「未実装」の区別は現状のコードに基づきます。AI に実装を指示する際は、本書の「モジュール責務」「API 契約」「状態遷移」「実装フェーズ」を制約として渡してください。

---

## 1. システム概要

### 1.1 何をするシステムか

CTFbasis は、CTFd とは独立した **チャレンジ配布・インスタンス管理専用の基盤** である。CTFd 側は「スコアボード・フラグ受付・チーム管理」に専念し、チャレンジの実行環境（コンテナ）は CTFbasis が別 VM で担当する。

```
[ CTFd VM ]  ──(問題文にリンク貼付)──▶  参加者
                                          │ クリック
                                          ▼
                              [ CTFbasis VM (本システム) ]
                                Backend API → k3s → チャレンジコンテナ
```

問題作成者は CTFbasis 上で問題を作成し、Docker イメージ（`docker save` の tar）をアップロードして公開する。公開すると固定 URL が払い出され、それを CTFd の問題文に貼る。参加者はそのリンク経由でチャレンジコンテナへ到達する。

### 1.2 提供する 2 つのアクセスパターン

| パターン | 説明 | 対象タイプ |
|---|---|---|
| A: 静的 / 共有型 | 全員が同一コンテナへアクセス。Publish 時に 1 台起動し固定 URL を払い出す | `web_shared`, `pwn` |
| B: 動的インスタンス型 | 参加者ごとに専用コンテナを生成し、専用 URL / 接続情報を返す | `web_private`, `ssh`, `boot2root` |

パターン B の「同一ユーザーの再アクセス判定」は `instances` テーブルの `(challenge_id, user_id)` 複合キー（アクティブなインスタンスに対するユニークインデックス）で行う。チーム共有は要件外（個人単位のみ）。

### 1.3 対応チャレンジタイプ

DB の `challenges.type` は次の 5 種（`CHECK` 制約あり）。

| DB type | 概要 | インスタンス | 接続方式 |
|---|---|---|---|
| `web_shared` | 通常の Web 問。全員同一環境 | 共通 1 台 | HTTPS サブドメイン（固定） |
| `web_private` | RCE / SSRF / Race など状態が壊れる問題 | ユーザーごと | HTTPS サブドメイン（動的） |
| `pwn` | 標準入出力バイナリの TCP 公開 | 共通（socat/xinetd） | TCP ポート |
| `ssh` | SSH ログインして root を取る問題 | ユーザーごと | SSH ポート（動的 NodePort） |
| `boot2root` | ファイルシステム全体が必要な問題 | ユーザーごと | SSH ポート（動的 NodePort） |

> 注意: `runtime` パッケージ内の `ChallengeType` 定数（`web-shared`, `web-per-user` 等、ハイフン区切り）と DB の `type` 値（`web_shared` 等、アンダースコア区切り）に**表記ゆれが存在する**。現状 `PublishChallenge` は `challenge.Type == string(runtime.TypeWebShared)`（= `"web-shared"`）で比較しているため、DB 値 `"web_shared"` とは一致しない。これは既知の不整合であり、フェーズ1で統一する（§9.1 参照）。

---

## 2. 技術スタック

| レイヤー | 技術 | 備考 |
|---|---|---|
| コンテナランタイム | k3s（本番）/ k3d（ローカル開発） | Kubernetes ベース、同一 VM 上で稼働 |
| Ingress / Reverse Proxy | Traefik v3（k3s 内蔵） | `IngressRoute` CRD、HTTP と TCP 両対応 |
| バックエンド API | Go + Echo v4 | `api/` 以下 |
| DB | PostgreSQL | sqlc + pgx/v5 |
| クエリ生成 | sqlc v1.31.1 | `api/db/sqlc/`（**編集禁止**） |
| マイグレーション | goose | `api/db/migrations/` |
| キャッシュ / キュー | Redis | ポート割当ロック等に将来利用予定 |
| プライベートレジストリ | registry:2 | チャレンジイメージ格納 |
| K8s クライアント | client-go（`kubernetes` + `dynamic`） | 静的リソース + Traefik CRD |
| Docker 連携 | `github.com/docker/docker/client` | アーティファクトの load / tag / push |
| 認証 | JWT（HS256） | echo-jwt v4 |
| 公開ドメイン | Cloudflare Tunnel + ワイルドカード | `*.{BASE_DOMAIN}`（別ドメイン、無料 Universal SSL 対象） |

### 2.1 ネットワーク公開の前提（確定事項）

- チャレンジ用に**メインドメインとは別のドメイン**を Cloudflare に移管済み。`*.{BASE_DOMAIN}` はゾーン第 1 階層のワイルドカードとなり、無料 Universal SSL でカバーされる。
- `cloudflared` の `config.yml` に `hostname: "*.{BASE_DOMAIN}" → service: http://localhost:<Traefikポート>` を 1 行登録。以降 k3s 側でホスト名が増減しても Tunnel 設定の変更は不要。
- Web 系（HTTP）は Host ヘッダを Traefik が読んで `IngressRoute` で振り分ける。SSH / TCP 系は Cloudflare Tunnel の TCP ingress または IP+ポート直教示で対応。

```yaml
# cloudflared/config.yml（抜粋）
tunnel: <tunnel-id>
credentials-file: /root/.cloudflared/<tunnel-id>.json
ingress:
  - hostname: "*.{BASE_DOMAIN}"
    service: http://localhost:8080   # Traefik のリスニングポート
  - service: http_status:404          # catch-all（必須）
```

---

## 3. スコープと実装フェーズ

### 3.1 MVP（フェーズ1）で「まず動かす」一本道

作成者が問題を作って公開し、参加者が静的 URL でアクセスできる、までを通す。

1. ロール付き認証（`player` / `author` / `admin` を JWT で判別できればよい）
2. Challenge CRUD
3. アーティファクトアップロード（Docker image tar → load → tag → private registry へ push）
4. Publish（`web_shared` のみ：k3s に Deployment/Service/IngressRoute/NetworkPolicy を作成し固定 URL 払い出し）

管理者専用機能・動的インスタンス生成・TTL cleanup worker は後回し（最悪サーバ側で対処可能なため）。ロール判別の仕組みだけは最初から持たせる。

### 3.2 全体フェーズ表

| フェーズ | 内容 | 実装状態（現状） |
|---|---|---|
| フェーズ0（基盤） | 認証、config、DB 接続、router、health | ✅ ほぼ完了 |
| フェーズ1（MVP） | Challenge CRUD、Artifact upload、Publish（web_shared）、k8s driver（web_shared のみ） | 🔧 CRUD/upload/publish あり、driver は web_shared のみ実装済み |
| フェーズ2（動的インスタンス） | Spawn/Get/Restart/Destroy、web_private の driver 実装、Instance 状態管理 | 🔧 service/handler の骨格あり、driver 未実装 |
| フェーズ3（SSH/TCP） | NodePort/TCP 割当、SSH 認証情報フロー、per-user-ssh テンプレート適用 | 🔧 DB・テンプレート・内部 API 経路あり、実処理未実装 |
| フェーズ4（運用） | TTL cleanup worker、管理 API、強制一括削除、統計 | 🔧 ハンドラは NotImplemented のスタブのみ |
| フェーズ5（将来） | 作成者向け Web GUI、アーティファクトのセキュリティバリデーション、保険（URL埋め込み識別子） | ⬜ 未着手 |

---

## 4. アーキテクチャ

### 4.1 レイヤー構成（4 層 + 実行基盤）

システムは「上位層が下位層に依存し、下位層は上位層を知らない」レイヤード設計で構成する。`handler` は HTTP 変換のみ、業務ロジックは `service`、コンテナ操作は `runtime` の interface 経由に限定する（`AGENTS.md` の規約と一致）。

```mermaid
flowchart TB
    Client["クライアント<br/>(CTFd 経由の参加者 / 作成者 / 管理者)"]

    subgraph Presentation["Presentation 層"]
        Router["router<br/>ルート定義・DI 配線"]
        MW["middleware<br/>JWT検証 / InternalToken"]
        Handler["handler<br/>入力検証・レスポンス整形"]
    end

    subgraph Application["Application 層"]
        ChallengeSvc["service.ChallengeService<br/>問題ライフサイクル・Publish"]
        InstanceSvc["service.InstanceService<br/>インスタンス生成・所有権・破棄"]
    end

    subgraph CrossCutting["Cross-cutting 層"]
        Auth["auth<br/>JWT発行/検証・bcrypt"]
        Config["config<br/>環境変数バインド"]
    end

    subgraph Infrastructure["Infrastructure 層"]
        DB["db + sqlc<br/>PostgreSQL アクセス"]
        Runtime["runtime.RuntimeDriver (interface)<br/>k8s driver / docker driver"]
        Docker["docker client<br/>image load/tag/push"]
    end

    subgraph Platform["実行基盤 (k3s / k3d)"]
        Traefik["Traefik v3<br/>IngressRoute / TCP"]
        SharedNS["Namespace: ctf-shared<br/>共通インスタンス"]
        PerUserNS["Namespace: inst-user-chall<br/>専用インスタンス(動的)"]
        Registry["Private Registry"]
    end

    Client --> Router
    Router --> MW --> Handler
    Router -. DI .-> ChallengeSvc
    Router -. DI .-> InstanceSvc
    Handler --> ChallengeSvc
    Handler --> InstanceSvc
    Handler --> Auth
    MW --> Auth
    ChallengeSvc --> DB
    ChallengeSvc --> Runtime
    ChallengeSvc --> Docker
    InstanceSvc --> DB
    InstanceSvc --> Runtime
    Runtime --> Traefik
    Runtime --> SharedNS
    Runtime --> PerUserNS
    Docker --> Registry
    ChallengeSvc -. reads .-> Config
    InstanceSvc -. reads .-> Config
```

### 4.2 実行基盤の構成（k3s）

```mermaid
flowchart TB
    subgraph VM["Challenge Infra VM (単一)"]
        API["Backend API (Go/Echo) :8080"]
        subgraph k3s["k3s (Kubernetes)"]
            subgraph sys["Namespace: ctf-system"]
                PG["PostgreSQL"]
                RD["Redis"]
                REG["Private Registry"]
            end
            subgraph shared["Namespace: ctf-shared"]
                WS["web_shared / pwn<br/>Deployment + Service + IngressRoute"]
            end
            subgraph peruser["Namespace: inst-{user}-{chall} (動的)"]
                PU["Deployment + Service<br/>IngressRoute or NodePort<br/>NetworkPolicy(隔離)"]
            end
            TR["Traefik v3 (内蔵)"]
        end
    end
    CF["Cloudflare Tunnel<br/>*.{BASE_DOMAIN}"] --> TR
    TR --> WS
    TR --> PU
    API --> PG
    API --> RD
    API --> REG
    API -->|client-go| k3s
```

---

## 5. モジュール責務

| モジュール | パス | 主責務 | 依存先 | 状態 |
|---|---|---|---|---|
| `router` | `internal/router/` | ルート定義、driver/service の DI 配線、CORS、ミドルウェア適用 | handler, middleware, service, runtime/k8s | ✅ |
| `middleware` | `internal/middleware/` | JWT 検証 → `user_id`/`role` を context へ。`X-Internal-Token` で内部 API 保護 | auth | ✅ |
| `handler` | `internal/handler/` | HTTP 入出力・DTO 変換・最小構文検査のみ。業務判断はしない | service, db（一部直接）| 一部 ✅ |
| `service.ChallengeService` | `internal/service/challenge.go` | 問題 CRUD、アーティファクト取り込み、Publish、web_shared の起動調停 | db, runtime, docker client, config | 🔧 |
| `service.InstanceService` | `internal/service/instance.go` | インスタンス起動（重複防止）、所有権チェック、破棄、再起動 | db, runtime, config | 🔧 |
| `auth` | `internal/auth/` | JWT 発行（access/refresh）・検証、bcrypt | golang-jwt | ✅ |
| `config` | `internal/config/` | 環境変数バインド、本番時の必須値検証 | godotenv | ✅ |
| `db` | `internal/db/` + `db/sqlc/` | pgxpool 接続、sqlc 生成クエリ | PostgreSQL | ✅ |
| `runtime` | `internal/runtime/` | `RuntimeDriver` interface と k8s/docker 実装 | client-go, docker | 🔧（web_shared のみ） |

### 5.1 責務の境界（AI への制約として明文化）

- `handler` から `runtime` を直接呼ばない。必ず `service` を経由する。
- `service` は Docker / Kubernetes の API を直接呼ばない。`runtime.RuntimeDriver` interface のみを使う（※現状 `ChallengeService.UploadArtifact` は docker client を直接使っている＝アーティファクト取り込みの例外。§9.2 で整理）。
- `db/sqlc/` は sqlc 生成物なので直接編集しない。クエリ変更は `db/queries/*.sql` を編集し `sqlc generate` で再生成。
- `middleware` は `user_id` / `role` の注入までを担当し、業務認可（所有者判定・公開可否）は `service` で行う。

---

## 6. データモデル（ER 図とスキーマ）

### 6.1 ER 図

```mermaid
erDiagram
    users ||--o{ challenges : "authors"
    users ||--o{ instances : "owns"
    challenges ||--o{ instances : "spawns"
    instances ||--o| ssh_credentials : "has"
    instances ||--o| tcp_port_allocations : "allocates"

    users {
        uuid id PK
        text username UK
        text hashed_password
        text role "player|author|admin"
        timestamptz created_at
    }
    challenges {
        uuid id PK
        text title
        text description
        text category
        text difficulty "easy|medium|hard|insane"
        uuid author_id FK
        text type "web_shared|web_private|pwn|boot2root|ssh"
        text image "nullable"
        int internal_port "nullable"
        text compose_hash "nullable"
        text resource_cpu "default 0.5"
        text resource_memory "default 256m"
        int ttl_seconds "default 1800"
        bool published "default false"
        timestamptz created_at
        timestamptz updated_at
    }
    instances {
        uuid id PK
        uuid challenge_id FK
        uuid user_id FK
        text phase "creating|running|failed|terminating|terminated"
        text conn_type "url|tcp|ssh (nullable)"
        text conn_url "nullable"
        text conn_host "nullable"
        int conn_port "nullable"
        timestamptz expires_at
        timestamptz created_at
    }
    ssh_credentials {
        uuid id PK
        uuid instance_id FK,UK
        text username "default ctf"
        text hashed_password
        text plain_password "初回GET後にNULL化"
        timestamptz created_at
    }
    tcp_port_allocations {
        uuid instance_id FK,UK
        int port UK
        timestamptz created_at
    }
```

### 6.2 重要な制約と設計判断

- `instances` の `uq_instances_active`：`(challenge_id, user_id)` に対する部分ユニークインデックス（`phase NOT IN ('terminating','terminated')` のときのみ有効）。同一ユーザーが同一チャレンジのアクティブインスタンスを二重起動できない。DB レベルで重複作成を防ぐ。
- `instances`・`challenges` の外部キーは `ON DELETE RESTRICT`。稼働中インスタンスが残っているチャレンジは削除できない。`DeleteChallenge` は将来、先に全インスタンスを削除してから本体を消す（現状は TODO コメントあり）。
- `ssh_credentials.plain_password`：初回 GET 後に `ConsumeSSHPlainPassword` で `NULL` 化する（平文を永続保持しない）。ハッシュのみ残す。
- `tcp_port_allocations.port`：`UNIQUE`。TCP/SSH の NodePort を DB 側でも一意管理し、`ListAllocatedPorts` で空きを探す。割当範囲は config の `TCP_PORT_RANGE_*` / `SSH_PORT_RANGE_*`。

---

## 7. 状態遷移

### 7.1 Challenge の状態遷移

Challenge は `published`（bool）と、アーティファクトの有無（`image`/`internal_port` が NULL か）で実質的な状態が決まる。設計上は次の論理状態として扱う。

```mermaid
stateDiagram-v2
    [*] --> Draft: CreateChallenge
    Draft --> Draft: UpdateChallenge (title/resource/ttl)
    Draft --> ArtifactUploaded: UploadArtifact<br/>(image/port/compose_hash 設定)
    ArtifactUploaded --> ArtifactUploaded: 再アップロード
    ArtifactUploaded --> Published: PublishChallenge<br/>(image必須チェック)
    Draft --> Published: PublishChallenge<br/>※image未設定なら400
    Published --> Unpublished: UnpublishChallenge
    Unpublished --> Published: 再Publish
    Published --> [*]: DeleteChallenge<br/>(稼働instanceがあると失敗)
    Draft --> [*]: DeleteChallenge
```

- Publish の前提条件：`web_shared` は `image` と `internal_port` が必須（未設定なら `challenge image is not configured` = 400）。
- Publish 時に `web_shared` の場合のみ `RuntimeDriver.Spawn` が呼ばれ、共通コンテナが起動して固定 URL が確定する。

### 7.2 Instance の状態遷移

`instances.phase` は `creating | running | failed | terminating | terminated`。

```mermaid
stateDiagram-v2
    [*] --> creating: CreateInstance (DBレコード作成)
    creating --> running: Spawn成功 → UpdateInstanceConnection
    creating --> terminated: Spawn失敗 → UpdateInstancePhase(terminated)
    running --> terminating: DestroyInstance / TTL切れ
    terminating --> terminated: driver.Destroy完了
    running --> running: RestartInstance (phase維持)
    terminated --> [*]
    failed --> [*]
```

- `SpawnInstance` はまず `GetActiveInstanceByUserAndChallenge` で既存アクティブを探し、あればそれを返す（冪等）。なければ `creating` でレコードを作り、`Spawn` 成功時に `running` + 接続情報へ更新、失敗時は `terminated` にする。
- TTL は `CreateInstance` の `NOW() + (ttl_seconds || ' seconds')::INTERVAL` で `expires_at` に設定。cleanup worker（未実装）が `ListExpiredInstances` を定期実行して破棄する。

---

## 8. API 仕様

ベースパス `/api`。認証は `Authorization: Bearer <access_token>`（`/api/auth/*` を除く）。内部 API は `/internal` 配下で `X-Internal-Token` 保護。

### 8.1 エンドポイント一覧

| Method | Path | ハンドラ | 認証 | 状態 |
|---|---|---|---|---|
| GET | `/health` | `Health` | 不要 | ✅ |
| POST | `/api/auth/login` | `Login` | 不要 | ✅ |
| POST | `/api/auth/refresh` | `Refresh` | 不要 | ✅ |
| GET | `/api/challenges` | `ListChallenges`（公開済みのみ） | JWT | ✅ |
| POST | `/api/challenges` | `CreateChallenge` | JWT | 🔧 service あり |
| GET | `/api/challenges/:id` | `GetChallenge`（未公開は admin のみ） | JWT | ✅ |
| PATCH | `/api/challenges/:id` | `UpdateChallenge` | JWT | 🔧 |
| DELETE | `/api/challenges/:id` | `DeleteChallenge` | JWT | 🔧 |
| POST | `/api/challenges/:id/publish` | `PublishChallenge` | JWT | 🔧 web_shared のみ |
| POST | `/api/challenges/:id/artifact` | `UploadChallengeArtifact` | JWT | 🔧 |
| POST | `/api/challenges/:id/instances` | `SpawnInstance` | JWT | 🔧 driver 依存 |
| GET | `/api/instances/:id` | `GetInstance` | JWT | 🔧 |
| POST | `/api/instances/:id/restart` | `RestartInstance` | JWT | 🔧 |
| DELETE | `/api/instances/:id` | `DestroyInstance` | JWT | 🔧 |
| GET | `/api/admin/instances` | `ListAdminInstances` | JWT(admin) | ⬜ NotImplemented |
| GET | `/api/admin/users` | `ListAdminUsers` | JWT(admin) | ⬜ NotImplemented |
| POST | `/api/admin/cleanup` | `CleanupAdminInstances` | JWT(admin) | ⬜ NotImplemented |
| GET | `/api/admin/stats` | `AdminStats` | JWT(admin) | ⬜ NotImplemented |
| POST | `/internal/instances/:id/credentials` | `RegisterInstanceCredentials` | X-Internal-Token | ⬜ NotImplemented |

### 8.2 主要リクエスト / レスポンス契約

CreateChallenge（`POST /api/challenges`）:

```jsonc
// Request (service.CreateChallengeRequest)
{
  "title": "Simple Web",       // 必須
  "description": "...",
  "category": "web",
  "difficulty": "medium",      // easy|medium|hard|insane
  "type": "web_shared"          // 必須。DBのCHECK制約に一致すること
}
// Response 201: sqlc.Challenge 全カラム
```

UpdateChallenge（`PATCH /api/challenges/:id`）: 空フィールドは現在値を維持（部分更新）。

```jsonc
{ "title": "...", "resource_cpu": "0.5", "resource_memory": "256m", "ttl_seconds": 1800 }
```

UploadChallengeArtifact（`POST /api/challenges/:id/artifact`）: `multipart/form-data`。

- `file`: `docker save` で出力した tar（`manifest.json` に RepoTags を含むこと）
- `internal_port`: 正の整数（必須）
- 処理: SHA256 で `compose_hash` 算出 → docker `ImageLoad` → `ImageTag`（`<registry>/<challengeID>:latest`）→ `ImagePush` → `UpdateChallengeArtifact` で DB 更新。

PublishChallenge（`POST /api/challenges/:id/publish`）:

- `web_shared` は `image`/`internal_port` 必須。未設定は `400 challenge image is not configured`。
- 成功時 `RuntimeDriver.Spawn` で共通コンテナ起動、URL は `https://web-<challengeID>.<BASE_DOMAIN>`。

SpawnInstance（`POST /api/challenges/:id/instances`）: 既存アクティブがあればそれを返す（冪等）。driver が nil なら `503`（`ErrRuntimeUnavailable`）。チャレンジ未公開/未設定なら `ErrChallengeNotReady`。

RegisterInstanceCredentials（内部）: SSH コンテナの entrypoint から呼ばれ、`{ "password": "..." }` を受けて `ssh_credentials` に bcrypt ハッシュ + 平文（初回 GET まで）を登録する。

---

## 9. シーケンス / フロー図

### 9.1 ログイン（実装済み）

```mermaid
sequenceDiagram
    participant C as クライアント
    participant H as handler.Login
    participant DB as db (sqlc)
    participant A as auth
    C->>H: POST /api/auth/login {username, password}
    H->>DB: GetUserByUsername(username)
    alt ユーザー無し
        DB-->>H: ErrNoRows
        H-->>C: 401 Unauthorized (列挙対策で統一)
    else 存在
        DB-->>H: User{hashed_password, role}
        H->>A: CheckPassword(hashed, password)
        alt 不一致
            A-->>H: false
            H-->>C: 401 Unauthorized
        else 一致
            A->>A: IssueTokenPair(user_id, role, secret, expireMin)
            A-->>H: {access_token, refresh_token}
            H-->>C: 200 {access_token, refresh_token}
        end
    end
```

補足: access トークンは `user_id`+`role`、refresh トークンは `role` を持たず 7 日固定。Refresh 時は DB から最新 role を引き直して再発行する（権限昇格の余地なし）。

### 9.2 アーティファクトアップロード → Publish（web_shared、MVP の核心）

```mermaid
sequenceDiagram
    participant Author as 作成者
    participant H as handler
    participant CS as ChallengeService
    participant Dk as docker client
    participant Reg as Private Registry
    participant DB as db
    participant RD as RuntimeDriver(k8s)
    participant K as k3s/Traefik

    Note over Author,Reg: 1. アーティファクトアップロード
    Author->>H: POST /challenges/:id/artifact (file=tar, internal_port)
    H->>CS: UploadArtifact(id, file, port)
    CS->>CS: tar を一時保存し SHA256(compose_hash) 算出
    CS->>CS: manifest.json から RepoTags 読取
    CS->>Dk: ImageLoad(tar)
    CS->>Dk: ImageTag(source → <registry>/<id>:latest)
    CS->>Dk: ImagePush(target)
    Dk->>Reg: push image
    CS->>DB: UpdateChallengeArtifact(image, port, compose_hash)
    DB-->>H: Challenge (ArtifactUploaded)

    Note over Author,K: 2. Publish
    Author->>H: POST /challenges/:id/publish
    H->>CS: PublishChallenge(id)
    CS->>DB: PublishChallenge (published=true)
    alt type == web_shared
        CS->>CS: image/port 必須チェック (無ければ 400)
        CS->>RD: Spawn(SpawnRequest{web_shared, image, port, ttl, resources})
        RD->>K: ensureNamespace(ctf-shared)
        RD->>K: Deployment / Service / NetworkPolicy / IngressRoute を reconcile
        RD-->>CS: ConnectionInfo{URL: https://web-<id>.<BASE_DOMAIN>}
    end
    CS-->>H: Challenge (Published)
    H-->>Author: 200 + URL を CTFd に貼る
```

> 既知の不整合（フェーズ1で修正）: `PublishChallenge` は `runtime.TypeWebShared`（`"web-shared"`）と DB の `type`（`"web_shared"`）を比較しており一致しない。修正方針は「タイプ表記を一元化（推奨は DB 値 `web_shared` に統一し、`runtime.ChallengeType` の定数値をアンダースコア表記へ変更、または変換関数を用意）」。同様に `k8s/driver.Spawn` も `runtime.TypeWebShared` 以外は `ErrNotImplemented` を返すため、変換を通す必要がある。

### 9.3 参加者アクセス（パターン A：静的 / 共有型）

```mermaid
flowchart LR
    A["参加者: CTFd の問題リンクをクリック"] --> B["Cloudflare エッジ"]
    B --> C["ワイルドカード ingress にマッチ"]
    C --> D["cloudflared → Traefik へ転送"]
    D --> E["Traefik が Host ヘッダで振り分け<br/>web-&lt;id&gt;.&lt;BASE_DOMAIN&gt;"]
    E --> F["ctf-shared の共通コンテナへ到達"]
    F --> G["問題に応答"]
```

### 9.4 動的インスタンス生成（パターン B、フェーズ2）

```mermaid
sequenceDiagram
    participant P as 参加者
    participant H as handler.SpawnInstance
    participant IS as InstanceService
    participant DB as db
    participant RD as RuntimeDriver(k8s)
    participant K as k3s

    P->>H: POST /challenges/:id/instances (JWT)
    H->>IS: SpawnInstance(challengeID, userID)
    IS->>DB: GetActiveInstanceByUserAndChallenge
    alt アクティブ有り (冪等)
        DB-->>IS: existing Instance
        IS-->>H: existing (そのまま返す)
    else 無し
        IS->>IS: driver == nil なら 503
        IS->>DB: GetChallenge (published & image & port 検証)
        IS->>DB: CreateInstance(phase=creating, expires_at=NOW+ttl)
        IS->>RD: Spawn(SpawnRequest{type, image, port, ttl, user, resources})
        RD->>K: Namespace(inst-user-chall) + Deployment/Service<br/>+ IngressRoute or NodePort + NetworkPolicy
        alt Spawn 失敗
            RD-->>IS: error
            IS->>DB: UpdateInstancePhase(terminated)
            IS-->>H: 500
        else 成功
            RD-->>IS: ConnectionInfo{url/host/port}
            IS->>DB: UpdateInstanceConnection(phase=running, conn_*)
            IS-->>H: Instance (running)
        end
    end
    H-->>P: 201 Instance {conn_url or host:port}
```

### 9.5 SSH 認証情報フロー（フェーズ3）

```mermaid
sequenceDiagram
    participant K as SSHコンテナ (entrypoint.sh)
    participant API as Internal API
    participant DB as db
    participant P as 参加者
    K->>K: ランダムパスワード生成 → chpasswd
    K->>API: POST /internal/instances/:id/credentials<br/>(X-Internal-Token, {password})
    API->>API: bcrypt でハッシュ化
    API->>DB: CreateSSHCredentials(instance_id, ctf, hash, plain)
    P->>API: GET /api/instances/:id
    API->>DB: GetSSHCredentials → 平文表示
    API->>DB: ConsumeSSHPlainPassword (plain_password=NULL)
    API-->>P: host:port + username + password (初回のみ)
```

### 9.6 TTL 監視 / 強制削除（フェーズ4）

```mermaid
flowchart TD
    A["cleanup worker (定期実行)"] --> B{"ListExpiredInstances に該当?"}
    B -- Yes --> C["driver.Destroy で k8s リソース削除"]
    C --> D["UpdateInstancePhase(terminated)"]
    C --> E["ReleasePort / ssh_credentials は CASCADE"]
    B -- No --> A
    F["管理者: POST /api/admin/cleanup"] --> G["全アクティブ instance を強制削除"]
    G --> C
```

---

## 10. 設定（環境変数）

`config.Load()` がバインドする。本番（`DEBUG != true`）では `JWT_SECRET` と `INTERNAL_API_TOKEN` がデフォルト値 `changeme` のままだと起動失敗する。

| 変数 | デフォルト | 用途 |
|---|---|---|
| `DEBUG` | false | 本番必須値チェックのバイパス |
| `BASE_DOMAIN` | challs.example.com | チャレンジ公開ドメイン（別ドメイン） |
| `POSTGRES_HOST/PORT/DB/USER/PASSWORD` | localhost / 5432 / ctfbasis... | DB 接続 |
| `REDIS_URL` | redis://localhost:6379 | キャッシュ / ポートロック（将来） |
| `JWT_SECRET` | changeme | JWT 署名鍵（本番必須変更） |
| `JWT_ALGORITHM` | HS256 | 署名アルゴリズム |
| `JWT_EXPIRE_MINUTES` | 1440 | access トークン TTL |
| `REGISTRY_URL` | registry.ctf-system...:5000 | private registry 参照 |
| `KUBECONFIG` | /etc/rancher/k3s/k3s.yaml | k3s kubeconfig |
| `IN_CLUSTER` | false | InClusterConfig を使うか |
| `DEFAULT_TTL_SECONDS` | 1800 | インスタンス既定 TTL |
| `MAX_INSTANCES_PER_USER` | 3 | 同時インスタンス上限（未強制） |
| `TCP_PORT_RANGE_START/END` | 30000 / 31000 | pwn/TCP ポート範囲 |
| `SSH_PORT_RANGE_START/END` | 32000 / 32767 | SSH NodePort 範囲 |
| `INTERNAL_API_TOKEN` | changeme | 内部 API 保護（本番必須変更） |
| `ALLOWED_ORIGINS` | http://localhost:5173 | CORS |
| `PORT` | 8080 | API リッスンポート |

---

## 11. セキュリティ設計

- 認証: JWT HS256。`ParseClaims` は HMAC 以外の `alg` を拒否（`alg:none` 対策）。ログインはユーザー列挙対策で失敗理由を `401` に統一。
- 認可: `middleware` は `user_id`/`role` 注入のみ。所有権判定は `InstanceService.getOwnedInstance`（`instance.UserID != userID` で `ErrInstanceForbidden`）、公開可否は `GetChallenge`（未公開は admin 以外 404）で service 側に集約。
- 内部 API: `/internal/*` は `X-Internal-Token` ヘッダー一致で保護。コンテナ → API の認証情報登録に限定。
- コンテナ隔離: 動的インスタンスは `inst-{user}-{chall}` Namespace + `NetworkPolicy`（Egress は DNS と API のみ、Ingress は必要ポートのみ）。`automountServiceAccountToken: false`。
- SSH 平文パスワード: 初回 GET 後に `NULL` 化し永続保持しない。
- Host ヘッダ検証: `runtime` が生成する `IngressRoute` は DB 登録済みホスト名のみをマッチ対象にし、想定外ホストの紛れ込みを防ぐ。
- アーティファクトバリデーション（フェーズ5・未実装）: `privileged`, `network_mode: host`, `pid: host`, ホスト bind mount, `restart: always` を含む定義は拒否する予定。

---

## 12. 実装手順（AI へ渡すフェーズ別タスク）

### フェーズ1（MVP）

1. タイプ表記の統一（§9.2 の不整合解消）: `runtime.ChallengeType` の定数値を DB 値（`web_shared` 等）に合わせるか、`db type → runtime type` の変換関数を `service` に追加。`PublishChallenge` と `k8s/driver.Spawn` の分岐を通す。
2. `CreateChallenge` の入力検証強化: `type` を DB の CHECK 制約値に限定、`difficulty` の既定補完。
3. `UploadArtifact` の最小検証: tar の `manifest.json` 検証（既にあり）＋ファイルサイズ上限をハンドラ/ミドルウェアで設定（`e.Server.MaxHeaderBytes` ではなくボディ制限）。
4. `PublishChallenge`: `web_shared` の起動フローを end-to-end で疎通（k3d ローカル）。URL 払い出しを確認。
5. `router_test.go` を拡張: 「未認証で弾く」「未公開 challenge が非 admin に 404」の振る舞いテスト。

### フェーズ2（動的インスタンス）

6. `k8s/driver.Spawn` に `web_private` 分岐を追加: `per-user-web.yaml` 相当のリソースを `inst-{user}-{chall}` Namespace に生成。ホスト名 `inst-<instanceID>.<BASE_DOMAIN>`。
7. `Destroy` を per-user Namespace ごと削除に対応（Namespace 削除で内包リソースを一括削除）。
8. `SpawnInstance` の冪等・失敗ロールバックを結合テスト。

### フェーズ3（SSH/TCP）

9. NodePort 割当ロジック: `ListAllocatedPorts` で空きを探し `AllocateTCPPort`。範囲は config。
10. `per-user-ssh.yaml` レンダリング適用と `RegisterInstanceCredentials` の実装。
11. `GetInstance` で SSH 資格情報を初回のみ返し `ConsumeSSHPlainPassword`。

### フェーズ4（運用）

12. cleanup worker: `ListExpiredInstances` を定期実行し `Destroy`＋`terminated` 化。`internal` 経路または独立 goroutine。
13. 管理 API: `ListAdminInstances` / `ListAdminUsers` / `CleanupAdminInstances`（全強制削除）/ `AdminStats`。`role == admin` を service で強制。
14. `DeleteChallenge`: 先に全インスタンス削除 → 本体削除（ON DELETE RESTRICT 回避）。

### フェーズ5（将来）

15. アーティファクトのセキュリティバリデーション（§11）。
16. 作成者向け Web GUI。
17. 保険（クッキーレス到達）: 専用 URL に identifier を埋め込み、クッキー欠落時も既存インスタンスへ到達。優先度低。

---

## 13. AI 実装指示テンプレート（制約セット）

以下をプロンプトに添えると出力のぶれが減る。

- `handler` は HTTP 入出力と DTO 変換のみ。業務判断・認可・状態遷移は `service` に置く。
- `service` はコンテナ操作を `runtime.RuntimeDriver` interface 経由で行い、client-go / docker API を直接呼ばない（アーティファクト取り込みは既存の例外として維持可）。
- `db/sqlc/` は編集しない。クエリ変更は `db/queries/*.sql` → `sqlc generate`。
- チャレンジタイプの文字列は DB の CHECK 制約値（`web_shared` 等）を正とし、`runtime` 側と食い違わせない。
- Challenge / Instance の状態遷移は §7 の図に従い、遷移は必ず service 経由で行う。
- k8s リソース名・ホスト名の規則: 共通=`chall-<id>` / `web-<challengeID>.<BASE_DOMAIN>`、動的=`inst-<user>-<chall>` Namespace / `inst-<instanceID>.<BASE_DOMAIN>`。
- 変更前に必ず実装計画（対象ファイル・影響範囲・確認方法）を提示し、無断コミット/push をしない（`AGENTS.md` 準拠）。

---

## 付録 A: ディレクトリ構成（実状）

```
CTFbasis/
├── api/
│   ├── cmd/server/main.go
│   ├── db/
│   │   ├── migrations/00001_init.sql        # users/challenges/instances/ssh_credentials/tcp_port_allocations
│   │   ├── queries/*.sql                    # sqlc 用（手書き）
│   │   └── sqlc/*.go                        # 生成コード（編集禁止）
│   └── internal/
│       ├── auth/{jwt.go,password.go}
│       ├── config/config.go
│       ├── db/db.go
│       ├── handler/{auth,challenges,instances,admin,health,handler,helper}.go
│       ├── middleware/{auth.go,internal.go}
│       ├── router/{router.go,router_test.go}
│       ├── runtime/{driver.go, k8s/driver.go, docker/driver.go}
│       └── service/{challenge.go,instance.go}
├── k8s/
│   ├── system/{namespace,postgres,redis,registry}.yaml
│   ├── shared/{namespace,networkpolicy}.yaml
│   ├── traefik/traefik-custom.yaml
│   └── templates/{per-user-web.yaml, per-user-ssh.yaml}
├── challenge-base-images/{web-base,pwn-base,ssh-base}/
├── scripts/{dev-cluster.sh, init-manifests.sh, setup-k3s.sh}
└── docs/{overview,architecture,challenge-author-guide,deployment}.md
```

## 付録 B: 現状の既知課題（要対応）

1. タイプ表記ゆれ（`runtime` ハイフン vs DB アンダースコア）→ フェーズ1 で統一。
2. `PublishChallenge` が `web_shared` 以外で URL を払い出さない（driver が `ErrNotImplemented`）→ フェーズ2 で拡張。
3. 管理 API・内部認証情報登録・cleanup worker は全て NotImplemented のスタブ。
4. `DeleteChallenge` が稼働中インスタンスで失敗する（ON DELETE RESTRICT）→ フェーズ4 で先行削除。
5. `MAX_INSTANCES_PER_USER` は config にあるが未強制 → フェーズ2 で `SpawnInstance` に組み込む。

## 追加事項
1. ユーザーデータの追加方法がない（開発時は手動でpsqlから投入）
2. 変更点　動的.sunak.net　という形式でwebshareに関しては変更。
3. ドメインは　動的.exnapmle.comという形式とする。クラウドフレアトンネルをfreeで動かせるのはファーストレベルまでのサブドメインであるため。chall等を間に挟むことはしない。