# CTFbasis

独立型 CTF チャレンジ配布・インスタンス管理基盤

> **開発中プロジェクトです。** 本番運用実績はまだなく、API・DBスキーマともに破壊的変更が入る可能性があります。

## 概要

CTFd とは独立した、チャレンジ配布・インスタンス管理専用の基盤です。
問題作成者が Dockerfile / イメージを登録するだけで、アクセスリンクの生成からコンテナ起動・TTL 管理までを自動化することを目的としています。

CTFd は「スコアボード・フラグ受付・チーム管理」に専念させ、チャレンジの実行環境は CTFbasis が別途担当する構成を想定しています。CTFd 側からは署名付き SSO 連携でシームレスにログインできます（[契約仕様](docs/ctfd-sso-contract.md)、CTFd 側プラグイン自体はこのリポジトリのスコープ外）。

```
[ CTFd ]  ←→ (SSO / Webhook)  ←→  [ CTFbasis（このシステム） ]
```

## 対応チャレンジタイプ

| タイプ | インスタンス | 接続方式 | 実装状況 |
|---|---|---|---|
| Web 共通 | 全員共通 1 台 | HTTPS サブドメイン | ✅ |
| Pwn / TCP | 共通 + NodePort | TCP ポート | ✅ |
| SSH 権限昇格 | ユーザー/チームごと | SSH ポート（動的） | ✅ |
| Boot2Root | ユーザー/チームごと | SSH ポート（動的） | ✅ |
| Web 専用 | ユーザー/チームごと | HTTPS サブドメイン（動的） | 🔧 未実装（k8s テンプレートのみ存在） |

## 技術スタック

- **Runtime**: k3s / k3d (Kubernetes)
- **Ingress / Reverse Proxy**: Traefik (k3s 内蔵)
- **Backend API**: Go + Echo v4
- **DB**: PostgreSQL（sqlc + pgx/v5）
- **Cache / Queue**: Redis
- **Image Registry**: registry:2 (Private)
- **Frontend**: Next.js (App Router) + TypeScript
- **Local Dev**: k3d

## ディレクトリ構成

```
CTFbasis/
├── k8s/                    # k3s に apply する YAML 一式
│   ├── system/             # 常駐サービス (API, DB, Registry...)
│   ├── shared/              # 共通インスタンス (Web共通, Pwn)
│   ├── traefik/             # HelmChartConfig によるカスタマイズ
│   └── templates/           # 専用インスタンス生成用 YAML テンプレート
├── api/                    # Backend API (Go/Echo)
│   ├── cmd/server/         # エントリーポイント
│   ├── db/                 # migration / queries / sqlc 生成コード
│   └── internal/           # auth / config / db / handler / middleware / router / service / runtime
├── web/                    # 問題作成者・プレイヤー向け Web GUI (Next.js)
├── challenge-base-images/  # チャレンジ用ベースイメージ
│   ├── web-base/
│   ├── pwn-base/
│   └── ssh-base/
├── scripts/                # セットアップ・運用スクリプト
└── docs/                   # 設計ドキュメント
```

## 現在の実装状況

**Backend API**
- ✅ 認証: `login` / `refresh` / `register` / CTFd SSO (`sso/ctfd`)
- ✅ チャレンジ CRUD、公開/非公開、アーティファクトアップロード
- ✅ インスタンス起動 (`spawn`) / 取得 / 再起動 / 破棄
- ✅ 管理 API（インスタンス・ユーザー一覧、cleanup、統計、ロール変更）
- ✅ TTL cleanup worker
- ✅ RuntimeDriver (Kubernetes 実装) — web_shared / pwn / ssh / boot2root
- 🔧 RuntimeDriver (Docker 実装) — interface 雛形のみ、未実装（k3s/k3d 環境が必須）
- 🔧 Web 専用（per-user web）チャレンジタイプの Spawn 未実装

**Frontend (web/)**
- ✅ ログイン / 新規登録 / CTFd SSO 受け口
- ✅ プレイヤー向け: チャレンジ一覧・詳細、インスタンス一覧・接続情報表示
- ✅ 問題作成者向け: チャレンジ登録・編集・一覧
- 🔧 管理者向け画面は未整備（API のみ実装済み）

詳細は [アーキテクチャ](docs/architecture.md) を参照してください。

## セットアップ

### ローカル開発 (k3d)

```bash
# k3d クラスタ起動
bash scripts/dev-cluster.sh

# マニフェスト適用
bash scripts/init-manifests.sh
```

Backend / Frontend をそれぞれ起動する場合は `.env.example` と `web/.env.example` を参考に `.env` を用意してください。

### 本番 (k3s)

```bash
# k3s インストール・初期設定
bash scripts/setup-k3s.sh
```

詳細な手順は [デプロイ手順](docs/deployment.md) を参照してください。

## ドキュメント

- [現状調査レポート & セキュア k8s 構成に向けた課題・方針 (2026-11-15)](docs/status-and-security-audit.md)
- [アーキテクチャ & セキュリティ監査ダッシュボード (HTML版)](docs/architecture-overview.html)
- [システム概要](docs/overview.md)
- [アーキテクチャ](docs/architecture.md)
- [問題作成者ガイド](docs/challenge-author-guide.md)
- [デプロイ手順](docs/deployment.md)
- [CTFd SSO 連携仕様](docs/ctfd-sso-contract.md)

## ライセンス

[MIT License](LICENSE)
