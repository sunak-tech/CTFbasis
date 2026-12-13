# アーキテクチャ

> ⚠️ **[2026-11-15 注記] 本ドキュメントの一部記述は初期設計時点のものです（履歴保持のため残しています）。現在の実コードとの主な差異：**
> - フロントエンド（`web/` Next.js）、`RuntimeDriver` の k8s 実装（`web_shared` / `pwn` / `ssh` / `boot2root`）、および `cleanup worker`（`api/internal/worker/cleanup.go`）は**すべて実装済み**です（`web_private` と Docker driver のみ未実装）。
> - 専用インスタンスの Namespace 名は Kubernetes の 63 文字制限対策のため、`inst-{user}-{chall}` ではなく **`inst-<instanceID>`** に変更されています。
> - k8s リソース生成は YAML テンプレートのレンダリング＋`kubectl apply` ではなく、`api/internal/runtime/k8s/driver.go` 内で **`client-go` を用いて構造体を直接組み立てる方式**で実装されています。
> - 最新の全体構成図とセキュリティ監査結果は [status-and-security-audit.md](status-and-security-audit.md) および [architecture-overview.html](architecture-overview.html) を参照してください。

## 技術スタック

| レイヤー | 技術 | 備考 |
|---|---|---|
| コンテナランタイム | **k3s** (本番) / **k3d** (ローカル開発) | Kubernetes ベース |
| Ingress / Reverse Proxy | **Traefik v3** | k3s に内蔵、HTTP と TCP 両対応 |
| バックエンド API | **Go + Echo v4** | `api/` 以下 |
| DB | **PostgreSQL** | sqlc + pgx/v5 でタイプセーフなクエリ |
| クエリ生成 | **sqlc** | `api/db/sqlc/` 以下に生成コード（編集禁止） |
| マイグレーション | **goose** | `api/db/migrations/` |
| プライベートレジストリ | **Distribution (registry:2)** | k8s Pod として常駐 |
| フロントエンド | 未実装 | 問題作成者向け管理 UI は設計対象 |

## なぜ k3s を使うのか

チャレンジインスタンスをユーザーごとに分離して管理するためには、コンテナのライフサイクル管理・ネットワーク分離・リソース制限を宣言的に扱える仕組みが必要です。

k3s を選定した理由：

- **Namespace による完全なネットワーク分離** — チームごとの専用インスタンスを `inst-{user}-{chall}` Namespace に閉じ込め、NetworkPolicy で Pod 間通信を制限できる
- **Traefik が標準内蔵** — HTTP の動的サブドメインルーティングと TCP ルーティングを追加構成なしで使える
- **マニフェストテンプレートによる動的生成** — インスタンス起動は YAML テンプレートを Backend API がレンダリングして `kubectl apply` するだけで完結する
- **軽量** — 1 VM でも動く。k3d でローカル開発環境を完全再現できる

## 全体構成

```
[ CTFd VM ]
    |
    | Webhook / API call
    v
[ Challenge Infra VM ]
    |
    +--[ Backend API (Go/Echo)  :8000 ]
    |       |
    |       +--[ PostgreSQL        ]  状態・メタデータ管理
    |       +--[ Private Registry  ]  チャレンジイメージ管理
    |       +--[ RuntimeDriver     ]  k8s / Docker 抽象化層
    |
    +--[ k3s (Kubernetes) ]
           |
           +-- Namespace: ctf-shared       共通インスタンス
           |     └── Web 共通チャレンジ (Deployment + IngressRoute)
           |
           +-- Namespace: inst-{user}-{chall}   専用インスタンス（動的生成）
                 ├── Deployment (チャレンジコンテナ)
                 ├── Service
                 ├── IngressRoute / NodePort (タイプにより分岐、Pwn/SSH/Boot2Root は NodePort)
                 └── NetworkPolicy (インスタンス間隔離)
```

## チャレンジタイプ別の動作

| タイプ | Namespace | ルーティング方式 | 接続例 |
|---|---|---|---|
| Web 共通 | `ctf-shared` | Traefik IngressRoute (固定ホスト) | `https://web-a.challs.example.com` |
| Web 専用 | `inst-{user}-{chall}` | Traefik IngressRoute (動的ホスト) | `https://inst-ab12.challs.example.com` |
| Pwn TCP | `inst-{user}-{chall}` | NodePort (動的ポート割当) | `nc challs.example.com 30001` |
| SSH 権限昇格 | `inst-{user}-{chall}` | NodePort (動的ポート割当) | `ssh ctf@challs.example.com -p 32017` |
| Boot2Root | `inst-{user}-{chall}` | NodePort (動的ポート割当) | `ssh ctf@challs.example.com -p 32031` |

## 動的インスタンス生成フロー

専用インスタンスが必要なチャレンジ（Web 専用・SSH・Boot2Root）は以下のフローで生成されます。

```
参加者がインスタンス要求
        |
        v
 Backend API が SpawnRequest を受信
        |
        v
 RuntimeDriver.Spawn() を呼び出し
        |
        v
 k8s Driver が YAML テンプレートをレンダリング
  (INSTANCE_ID, USER_ID, CHALL_ID, IMAGE, TTL等を埋め込み)
        |
        v
 kubectl apply → Namespace + Deployment + Service + IngressRoute/NodePort + NetworkPolicy を一括作成
        |
        v
 ConnectionInfo (URL or host:port) を返す
        |
        v
 DB に接続情報・TTL を保存 → 参加者にリンクを返す
```

**SSH チャレンジの認証情報フロー（`per-user-ssh.yaml`）**

コンテナ起動時に `entrypoint.sh` がランダムパスワードを生成し、Internal API (`/internal/instances/:id/credentials`) を叩いて API に登録します。これにより API 側でパスワードを持たずに済みます。

## RuntimeDriver Interface

コンテナランタイムの差異を吸収するため、`api/internal/runtime/driver.go` に interface を定義しています。

```go
type RuntimeDriver interface {
    Spawn(ctx context.Context, req SpawnRequest) (*ConnectionInfo, error)
    Destroy(ctx context.Context, instanceID string) error
    Status(ctx context.Context, instanceID string) (*InstanceStatus, error)
    Restart(ctx context.Context, instanceID string) error
}
```

現在 `runtime/k8s/` と `runtime/docker/` の 2 実装が存在しますが、いずれも interface の雛形のみで実処理は未実装です。
`KUBECONFIG` 環境変数が設定されていれば k8s driver を、なければ docker driver を使う想定です。

## 認証

- **JWT (HS256)** — アクセストークン (TTL: `JWT_EXPIRE_MINUTES`) + リフレッシュトークン (7日固定)
- JWT payload: `user_id`、`role`
- Echo ミドルウェアがトークンを検証し、`user_id` / `role` を `echo.Context` に詰める
- `/internal/*` は JWT ではなく `X-Internal-Token` ヘッダーで保護（コンテナ→API の内部通信用）

## TTL 管理

- インスタンス起動時に Kubernetes Namespace ラベル `ctf/expires-at` に UNIX タイムスタンプを記録
- cleanup worker (未実装) が定期的に期限切れ Namespace を検出して削除する想定
- DB の `instances` テーブルにも `expires_at` カラムがあり、二重管理で整合性を保つ

## ディレクトリ構成

```
CTFbasis/
├── k8s/                        k3s に apply する YAML 一式
│   ├── system/                 常駐サービス (PostgreSQL, Registry, Redis)
│   ├── shared/                 共通インスタンス用マニフェスト
│   ├── traefik/                HelmChartConfig によるカスタマイズ
│   └── templates/              専用インスタンス生成用 YAML テンプレート
│       ├── per-user-web.yaml   Web 専用インスタンス
│       └── per-user-ssh.yaml   SSH / Boot2Root インスタンス
├── api/                        Backend API (Go/Echo)
│   ├── cmd/server/             エントリーポイント
│   ├── db/
│   │   ├── migrations/         goose マイグレーションファイル
│   │   ├── queries/            sqlc 用 SQL クエリ
│   │   └── sqlc/               sqlc 生成コード（編集禁止）
│   └── internal/
│       ├── auth/               JWT 発行・検証、bcrypt
│       ├── config/             環境変数バインド
│       ├── db/                 pgxpool 接続管理
│       ├── handler/            Echo ハンドラ
│       ├── middleware/         JWT 検証・InternalToken
│       ├── router/             ルート定義
│       └── runtime/            RuntimeDriver interface + k8s/docker 実装
├── challenge-base-images/      チャレンジ用ベースイメージ
│   ├── web-base/
│   ├── pwn-base/
│   └── ssh-base/
├── scripts/                    セットアップ・運用スクリプト（未作成）
└── docs/                       設計ドキュメント
```
