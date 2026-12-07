# CTFbasis — システム概要

> ⚠️ **[2026-11-15 注記] 本ドキュメントの「未実装」表記や「FastAPI」等の記述は初期設計時点の古いものです（履歴保持のため残しています）。**
> 現在は Go + Echo バックエンドおよび Next.js フロントエンドでフェーズ4相当（`web_shared` / `pwn` / `ssh` / `boot2root`、TTL Cleanup Worker、CTFd SSO 受け口）まで実装済みです。最新の構成・実装状況・セキュリティ課題は [status-and-security-audit.md](status-and-security-audit.md) および [architecture-overview.html](architecture-overview.html) を参照してください。

## 何をするシステムか

CTFbasis は、CTFd とは独立した **チャレンジ配布・インスタンス管理専用の基盤**です。
問題作成者が Dockerfile と Compose ファイルをアップロードするだけで、アクセスリンクの生成からコンテナ起動・TTL 管理までを自動化することを目的としています。

CTFd は「スコアボード・フラグ受付・チーム管理」に専念させ、チャレンジの実行環境は CTFbasis が別 VM で担当します。

```
[ CTFd VM ]  ←→ (Webhook / API)  ←→  [ CTFbasis VM (このシステム) ]
```

## 対応チャレンジタイプ

| タイプ | インスタンス数 | 接続方式 | 状態 |
|---|---|---|---|
| Web 共通 | 全員共通 1 台 | HTTPS サブドメイン（固定） | 🔧 未実装 |
| Web 専用 | ユーザー/チームごと | HTTPS サブドメイン（動的） | 🔧 未実装 |
| Pwn / TCP | 共通 + socat/xinetd | TCP ポート | 🔧 未実装 |
| SSH 権限昇格 | ユーザー/チームごと | SSH ポート（動的） | 🔧 未実装 |
| Boot2Root | ユーザー/チームごと | SSH ポート（動的） | 🔧 未実装 |

## 主要コンポーネント

| コンポーネント | 役割 | 実装状態 |
|---|---|---|
| Backend API (Go/Echo) | チャレンジ・インスタンス管理の REST API | 認証のみ実装済み |
| PostgreSQL | 全状態の永続化 | 動作中 |
| Traefik (k3s 内蔵) | HTTP/TCP ルーティング・TLS 終端 | k8s マニフェストあり |
| k3s / k3d | コンテナランタイム（本番/開発） | マニフェストあり |
| Private Registry | チャレンジイメージの保管 | k8s マニフェストあり |
| RuntimeDriver (interface) | k8s / Docker 両対応の抽象化層 | interface のみ実装済み |

## 実装ステータス

- ✅ `POST /api/auth/login` — ログイン・JWT 発行
- ✅ `POST /api/auth/refresh` — トークンリフレッシュ
- 🔧 `GET/POST /api/challenges` — チャレンジ CRUD
- 🔧 `POST /api/challenges/:id/instances` — インスタンス起動
- 🔧 `GET/DELETE /api/instances/:id` — インスタンス管理
- 🔧 `/api/admin/*` — 管理 API
- 🔧 RuntimeDriver (k8s) — `Spawn` / `Destroy` / `Status` の実処理
- 🔧 問題作成者向け Web GUI
- 🔧 TTL cleanup worker

詳細は [アーキテクチャ](architecture.md) を参照。


Phase 0：基盤セットアップ（先にやる）
GitHubリポジトリ作成、上記構成でディレクトリ骨格だけ作る

.gitignore（Python / Node / k8s secrets 除外）

k3d でローカルクラスタ起動確認

Traefik内蔵の動作確認（kubectl get pods -n kube-system）

challenge-base-images 3種類をビルドして動作確認

Phase 1：API骨格
FastAPI プロジェクト初期化

PostgreSQL / Redis を k8s/system に定義

DBスキーマ設計（challenges / instances / users）

認証（JWT）

RuntimeDriver 抽象クラスだけ先に切る

Phase 2：共通インスタンス系（簡単な方から）
shared_web 実装（固定Deployment + Traefik IngressRoute）

shared_tcp 実装（Pwn、socat/xinetd）

Phase 3：専用インスタンス系（k8s本番）
per_user_web 実装（Namespace動的生成 + IngressRoute）

per_user_ssh 実装（動的パスワード生成 + NodePort）

NetworkPolicy でnamespace間隔離

TTL cleanup worker

Phase 4：フロントエンド
作成者GUI（チャレンジ登録、イメージアップロード）

プレイヤーGUI（インスタンス起動・接続情報表示）

管理者画面（全インスタンス一覧、強制破棄）

Phase 5：仕上げ
scripts/setup-k3s.sh で1コマンドセットアップ

challenge-author-guide.md 執筆

boot2root用VMランタイム（余裕があれば）
