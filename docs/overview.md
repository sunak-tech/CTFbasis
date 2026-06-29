# CTFbasis — システム概要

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
