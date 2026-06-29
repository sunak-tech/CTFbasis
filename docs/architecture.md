# アーキテクチャ

## 技術スタック

| レイヤー | 技術 | 備考 |
|---|---|---|
| バックエンド API | Go + **Echo v4** | `api/` 以下 |
| DB | PostgreSQL | sqlc + pgx/v5 でタイプセーフなクエリ |
| クエリ生成 | sqlc | `api/db/sqlc/` 以下に生成コード |
| マイグレーション | goose | `api/db/migrations/` |
| ルーティング/TLS | Traefik v3 | k3s 内蔵の Ingress / TCP ルート |
| コンテナランタイム | Docker / Kubernetes | チャレンジインスタンスの管理 |
| プライベートレジストリ | Distribution (registry:2) | 問題作成者がイメージをpushする先 |
| フロントエンド | 未実装 | 管理パネル・問題作成者UI は設計対象 |

## 全体構成

```
[ CTFd VM ]
     |  Webhook / API call
     v
```
[ Challenge Infra VM ]
     |
     +--[ Backend API (Go/Echo) ]
     |       |
     |       +--[ PostgreSQL ]        状態管理
     |       +--[ Private Registry ]  イメージ管理
     |
     +--[ Docker Engine ]
           |
           +-- ctf-shared/            共通インスタンス
           |     ├── Web 共通チャレンジ
           |     └── Pwn (socat/xinetd)
           |
           +-- inst-{team}-{chall}/   専用インスタンス（動的）
                 ├── Container
                 └── Traefik labels (動的ルート)
```

## チャレンジタイプ別の接続方式

| タイプ | インスタンス | ルーティング | 接続例 |
|---|---|---|---|
| Web 共通 | 全員共通1台 | Traefik HTTP (固定サブドメイン) | `https://web-a.challs.example.com` |
| Web 専用 | チームごと | Traefik HTTP (動的サブドメイン) | `https://inst-ab12.challs.example.com` |
| Pwn TCP | 共通・スレッド分離 | Traefik TCP EntryPoint | `nc challs.example.com 30001` |
| SSH 権限昇格 | チームごと | 動的ポートマッピング | `ssh ctf@challs.example.com -p 32017` |
| Boot2Root | チームごと | 動的ポートマッピング | `ssh ctf@challs.example.com -p 32031` |

## ディレクトリ構成

```
CTFbasis/
├── api/                    Go バックエンド
│   ├── cmd/server/         エントリーポイント
│   ├── db/
│   │   ├── migrations/     goose マイグレーションファイル
│   │   ├── queries/        sqlc 用 SQL クエリ
│   │   └── sqlc/           sqlc 生成コード（編集禁止）
│   └── internal/
│       ├── auth/           JWT 発行・検証、bcrypt
│       ├── config/         環境変数バインド
│       ├── db/             pgxpool 接続管理
│       ├── handler/        Echo ハンドラ
│       ├── middleware/     JWT 検証・InternalToken
│       └── router/         ルート定義
├── docs/                   ドキュメント
└── scripts/                k3d / k3s / manifests の操作スクリプト

```

## 実装メモ

- 認証は JWT (HS256) の login / refresh まで実装済みです。
- チャレンジ、インスタンス、管理系 API はルーティングだけ先に切ってあり、ハンドラ本体は TODO です。
- runtime は `docker` と `k8s` の interface はありますが、実処理は未実装です。

## 認証

- **JWT (HS256)** — アクセストークン（期限: `JWT_EXPIRE_MINUTES`）+ リフレッシュトークン（7日）
- payload: `user_id`, `role`
- Echo ミドルウェアがトークンを検証し、`user_id` / `role` を `echo.Context` に詰める
- `/internal/*` エンドポイントは JWT ではなく `INTERNAL_API_TOKEN` ヘッダーで保護

## TTL 管理

- コンテナ起動時に Docker ラベル `ctf.expires_at` に UNIX タイムスタンプを記録
- cleanup worker が定期的に期限切れコンテナを停止・削除
