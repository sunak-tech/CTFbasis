# CTFbasis

独立型 CTF チャレンジ配布・インスタンス管理基盤

## 概要

CTFd とは独立した、チャレンジ配布・インスタンス管理専用の Web システムです。
問題作成者は GUI からチャレンジを登録し、Docker イメージまたは Compose 定義を投入するだけで、公開用リンクや接続先が自動生成されます。

## 対応チャレンジタイプ

| タイプ | インスタンス | 接続方式 |
|---|---|---|
| Web 共通 | 全員共通 1 台 | HTTPS サブドメイン |
| Web 専用 | ユーザー/チームごと | HTTPS サブドメイン（動的） |
| Pwn / TCP | 共通 + socat/xinetd | TCP ポート |
| SSH 権限昇格 | ユーザー/チームごと | SSH ポート（動的） |
| Boot2Root | ユーザー/チームごと | SSH ポート（動的） |

## 技術スタック

- **Runtime**: k3s (Kubernetes)
- **Ingress / Reverse Proxy**: Traefik (k3s 内蔵)
- **Backend API**: FastAPI (Python)
- **Frontend**: SvelteKit
- **DB**: PostgreSQL
- **Cache / Queue**: Redis
- **Image Registry**: registry:2 (Private)
- **Local Dev**: k3d

## ディレクトリ構成

```
CTFbasis/
├── k8s/                    # k3s に apply する YAML 一式
│   ├── system/             # 常駐サービス (API, DB, Registry...)
│   ├── shared/             # 共通インスタンス (Web共通, Pwn)
│   ├── traefik/            # HelmChartConfig によるカスタマイズ
│   └── templates/          # 専用インスタンス生成用 YAML テンプレート
├── api/                    # Backend API (FastAPI)
├── frontend/               # Web UI (SvelteKit)
├── challenge-base-images/  # チャレンジ用ベースイメージ
│   ├── web-base/
│   ├── pwn-base/
│   └── ssh-base/
├── scripts/                # セットアップ・運用スクリプト
└── docs/                   # 設計ドキュメント
```

## セットアップ

### ローカル開発 (k3d)

```bash
# k3d クラスタ起動
bash scripts/dev-cluster.sh

# マニフェスト適用
bash scripts/init-manifests.sh
```

### 本番 (k3s)

```bash
# k3s インストール・初期設定
bash scripts/setup-k3s.sh
```

## ドキュメント

- [アーキテクチャ](docs/architecture.md)
- [問題作成者ガイド](docs/challenge-author-guide.md)
- [デプロイ手順](docs/deployment.md)
