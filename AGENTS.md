# AGENTS.md

## Project Overview

CTFbasis は CTFd とは独立した、CTF チャレンジの配布・インスタンス管理基盤です。
Go + Echo のバックエンド API から k3s (k3d) 上にチャレンジコンテナを動的生成し、
Traefik 経由でユーザーごとに隔離されたインスタンスを提供します。

## Repository Structure
CTFbasis/
├── api/ Backend API (Go/Echo)
│ ├── cmd/server/ エントリーポイント
│ ├── db/
│ │ ├── migrations/ goose マイグレーション
│ │ ├── queries/ sqlc 用 SQL クエリ（手で書く）
│ │ └── sqlc/ sqlc 生成コード（絶対に手で編集しない）
│ └── internal/
│ ├── auth/ JWT 発行・検証、bcrypt
│ ├── config/ 環境変数バインド
│ ├── db/ pgxpool 接続管理
│ ├── handler/ Echo ハンドラ（薄く、ロジックは service/runtime に委譲）
│ ├── middleware/ JWT 検証・InternalToken
│ ├── router/ ルート定義
│ ├── service/ ビジネスロジック本体
│ └── runtime/ RuntimeDriver interface + k8s/docker 実装
├── k8s/
│ ├── system/ 常駐サービス (Postgres, Redis, Registry)
│ ├── shared/ 共通インスタンス用マニフェスト
│ ├── traefik/ HelmChartConfig
│ └── templates/ 動的インスタンス生成用 YAML テンプレート
├── challenge-base-images/ チャレンジ用ベースイメージ
├── scripts/ セットアップ・運用スクリプト
└── docs/ 設計ドキュメント（architecture.md 等）

text

## Build & Test

- Backend は `api/` 以下で作業する。ローカル環境は Windows で、`GOOS`/`CGO_ENABLED` を弄ると
  Docker クライアント (`github.com/docker/docker/client`) の import があるパッケージがビルド不可になる。
  **`go build`・`go test` はデフォルトの Windows 設定のまま実行する**（`GOOS=linux` 等は付けない）。
- Linux 向けの実ビルドは Dockerfile のマルチステージビルド内で行う想定。ローカルでのクロスビルドは不要。

## Database / sqlc

- `api/db/sqlc/` は sqlc の生成コードなので**絶対に直接編集しない**。
- クエリを追加・変更する場合は `api/db/queries/*.sql` を編集し、`sqlc generate` で再生成する。
- `sqlc.yaml` の `package` 設定に注意する。パッケージ名がディレクトリ名と一致していない場合があるため、
  import 時はエイリアスを使う（例: `sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"`）。

## Kubernetes / k3s

- ローカル動作確認は k3d、本番は k3s を使う。
- `k8s/templates/*.yaml` は `{{ VAR }}` 形式のプレースホルダを含むテンプレートで、
  Backend API がレンダリングしてから `kubectl apply` する想定。テンプレート自体をそのまま apply しない。
- `k8s/system/` は常駐基盤なので、変更時は既存の Namespace 構成を壊さないよう注意する。
- 新しいチャレンジタイプ用テンプレートを追加する場合は `per-user-web.yaml` / `per-user-ssh.yaml` の構成
  （Namespace + Deployment + Service + IngressRoute + NetworkPolicy）に合わせる。

## Code Conventions

- Handler 層 (`internal/handler/`) はリクエスト/レスポンスの変換のみ行い、ロジックは `internal/service/` に置く。
- コンテナランタイムの操作は `internal/runtime/` の `RuntimeDriver` interface を経由する。
  `service` 層から Docker/Kubernetes の API を直接呼ばない。

## Restrictions (必須)

- **実装・変更・pushは必ず事前に許可を取ること。** 無断で実装を進めたり、コミット・pushを行わない。
- **実装に着手する前に、必ず実装手順を計画し、その計画を提示してから作業を始めること。** 計画には
  変更対象ファイル、影響範囲、確認方法を含める。
- `.env` や credentials 系ファイル（DBパスワード、JWT シークレット、Cloudflare トークンなど）を
  コミットしない。`.env.example` のみを更新する。
- `api/db/sqlc/` 配下のファイルを、sqlc 生成以外の目的で編集しない。

## Further Reading

- `docs/architecture.md` — 全体アーキテクチャ、RuntimeDriver、TTL 管理
- `docs/challenge-author-guide.md` — チャレンジ作成者向けガイド
- `docs/deployment.md` — デプロイ手順