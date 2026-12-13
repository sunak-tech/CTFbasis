# CTFbasis

独立型 CTF チャレンジ配布・インスタンス管理基盤

> **開発中プロジェクトです。** 本番運用実績はまだなく、API・DB スキーマともに破壊的変更が入る可能性があります。

## 概要

CTFd とは独立した、チャレンジ配布・インスタンス管理専用の基盤です。
問題作成者がイメージ tar（`docker save` 形式）を登録するだけで、`go-containerregistry` によるレジストリ Push（`docker.sock` 不要）・アクセスリンク生成・コンテナ起動・TTL 自動回収までを自動化します。

CTFd は「スコアボード・フラグ受付・チーム管理」に専念させ、チャレンジの実行環境は CTFbasis が担当する構成を想定しています。CTFd 側からは署名付き SSO 連携でシームレスにログインできます（[CTFd SSO 連携仕様](docs/history/ctfd-sso-contract.md)、CTFd 側プラグイン自体はこのリポジトリのスコープ外）。

```
[ CTFd ]  ←→ (SSO / Webhook)  ←→  [ CTFbasis（このシステム） ]
```

## 対応チャレンジタイプ

| タイプ | インスタンス | 接続方式 | 実装状況 |
|---|---|---|---|
| `web_shared` (Web 共通) | 全員共通 1 台 (`ctf-shared`) | HTTPS サブドメイン (`web-<id>.<domain>`) | ✅ |
| `web_private` (Web 専用) | ユーザー/チームごと (`inst-<id>`) | HTTPS サブドメイン (`inst-<id>.<domain>`) | ✅ |
| `pwn` (Pwn / TCP) | ユーザー/チームごと (`inst-<id>`) | TCP NodePort (`30000-31000`) | ✅ |
| `ssh` (SSH 権限昇格) | ユーザー/チームごと (`inst-<id>`) | SSH NodePort (`32000-32767`) + 動的パスワード | ✅ |
| `boot2root` (Boot2Root) | ユーザー/チームごと (`inst-<id>`) | SSH NodePort (`32000-32767`) + 動的パスワード | ✅ |

## 技術スタック

- **Runtime**: Proxmox VE 3 層 k3s クラスタ（Control-Plane / System Worker / Challenge Worker）/ ローカル開発 k3d
- **Sandbox**: gVisor (`runsc`, 既定) / `runc` / `kata`（問題別 `RuntimeClass` 切替）
- **CNI / Policy**: Cilium (eBPF / `kube-proxy` 置換 / Hubble) + `CiliumClusterwideNetworkPolicy` + `ValidatingAdmissionPolicy`
- **Ingress / External Access**: Traefik v3 (Helm 管理) + Cloudflare Tunnel (`cloudflared`)
- **OCI Registry & Image Push**: Zot OCI Registry（`cert-manager` 内部 Root CA TLS + `api-pusher`/`node-puller` RBAC）+ `go-containerregistry`（`docker.sock` 不使用・`@sha256` Digest 固定）
- **Backend API**: Go + Echo v4
- **DB**: PostgreSQL 16 (`sqlc` + `pgx/v5`)
- **Cache**: Redis
- **Frontend**: Next.js (App Router) + TypeScript
- **IaC**: Helmfile (`k8s/platform/`) + Kustomize (`k8s/apps/`)

## ディレクトリ構成

```
CTFbasis/
├── k8s/
│   ├── platform/               # クラスタ基盤アドオン (Helmfile + ポリシー)
│   │   ├── helmfile.yaml       # Cilium / cert-manager / Traefik / Zot 定義
│   │   ├── cilium/             # eBPF CNI + Hubble values
│   │   ├── cert-manager/       # 内部 Root CA + Zot TLS 証明書
│   │   ├── traefik/            # Traefik v3 values
│   │   ├── zot/                # Zot OCI Registry values (TLS + RBAC)
│   │   ├── kube-system/        # local-path-provisioner System Worker 固定設定
│   │   └── policies/           # RuntimeClass, CCNP, Zot CNP, ValidatingAdmissionPolicy
│   └── apps/                   # CTFbasis アプリ本体 (Kustomize)
│       ├── base/               # Namespaces, RBAC, Postgres, Redis, API, Web, NetworkPolicy
│       └── overlays/
│           ├── dev-k3d/        # ローカル k3d 開発環境用オーバーレイ
│           └── prod-proxmox/   # 本番 3 層 Proxmox k3s 用オーバーレイ
├── api/                        # Backend API (Go/Echo)
│   ├── cmd/server/             # エントリーポイント
│   ├── db/                     # migration / queries / sqlc 生成コード
│   └── internal/               # auth / config / db / handler / middleware / router / service / runtime
├── web/                        # 問題作成者・プレイヤー向け Web GUI (Next.js)
├── challenge-base-images/      # チャレンジ用ベースイメージ (web-base / pwn-base / ssh-base)
├── scripts/                    # 開発クラスタ構築スクリプト (dev-cluster.sh)
└── docs/                       # 設計書・検証ガイド・監査レポート（旧文書は docs/history/）
```

## 現在の実装状況

**Backend API (`api/`)**
- ✅ 認証: `login` / `refresh` / `register` / CTFd SSO (`sso/ctfd`)（`token_type` 検証・本番シークレット検証）
- ✅ チャレンジ CRUD、公開/非公開、Artifact tar アップロード（`go-containerregistry` 直接 Push & Digest 固定）
- ✅ インスタンス起動 (`spawn`) / 取得 / 再起動 / 破棄、SSH/Boot2Root 向けインスタンス別 HMAC-SHA256 資格情報コールバック
- ✅ 管理 API（インスタンス・ユーザー一覧、cleanup、統計、ロール変更）
- ✅ TTL cleanup worker & 孤児 `inst-*` Namespace 回収
- ✅ Kubernetes RuntimeDriver — `web_shared` / `web_private` / `pwn` / `ssh` / `boot2root` 全 5 タイプ対応（gVisor 既定・`ctf.io/pool` 配置・NetworkPolicy・Traefik IngressRoute 自動生成）

**Frontend (`web/`)**
- ✅ ログイン / 新規登録 / CTFd SSO 受け口
- ✅ プレイヤー向け: チャレンジ一覧・詳細（`web_shared` 直接リンク・`ssh`/`boot2root` 資格情報ポーリング対応）、インスタンス一覧・接続情報表示
- ✅ 問題作成者向け: チャレンジ登録・編集・一覧・Artifact tar アップロード
- 🔧 管理者向け画面は未整備（API のみ実装済み）

詳細な設計・アーキテクチャは [3 層 Proxmox セキュアインフラ詳細設計書 & Runbook](docs/secure-infra-blueprint.md) を参照してください。

## セットアップ

### ローカル開発 (`dev-k3d`)

擬似 3 層（control-plane / system / challenge）の k3d クラスタとローカルレジストリ（`k3d-ctfbasis-reg:5000`）を起動し、Kustomize オーバーレイ `k8s/apps/overlays/dev-k3d` を適用します。

```bash
# 1. k3d 開発クラスタ + ローカルレジストリ起動
bash scripts/dev-cluster.sh

# 2. 開発用 Secret (ctfbasis-secrets) を作成後、dev-k3d オーバーレイを適用
kubectl apply -k k8s/apps/overlays/dev-k3d
```

Backend をローカル単体起動する場合は `.env.example` を参考に `.env` を用意してください。
Secret 作成・イメージビルド・E2E 検証を含む詳細な手順は [ローカル k3d 検証ガイド](docs/local-k3d-verification.md) を参照してください。

### 本番構築 (Proxmox VE 3 層 k3s)

本番環境は `k8s/platform/`（Helmfile + ポリシー）と `k8s/apps/overlays/prod-proxmox`（Kustomize）を用いて Phase 1〜6 の順で段階構築します。

```bash
# 基盤アドオン・ポリシー適用（cert-manager / internal-ca / Zot / Cilium / Traefik / Policies）
helmfile -f k8s/platform/helmfile.yaml sync
kubectl apply -k k8s/platform/policies

# アプリケーション本体適用（ctfbasis-secrets / cloudflared-token 作成後）
kubectl apply -k k8s/apps/overlays/prod-proxmox
```

VM 構成・Proxmox Firewall・Zot TLS/RBAC・gVisor・検証チェックリストの完全な手順は [3 層 Proxmox セキュアインフラ詳細設計書 & Runbook](docs/secure-infra-blueprint.md) を参照してください。

## ドキュメント

### 現行ドキュメント
- [3 層 Proxmox セキュアインフラ詳細設計書 & 段階構築 Runbook](docs/secure-infra-blueprint.md)
- [ローカル k3d 検証ガイド](docs/local-k3d-verification.md)
- [セキュアインフラ実装計画書](docs/secure-infra-implementation-plan.md)
- [Track A IaC 実装計画書](docs/track-a-iac-implementation-plan.md)
- [リポジトリ横断 整合性・リスク監査レポート (2026-12-11)](docs/repo-consistency-audit-2026-12-11.md)

### アーカイブドキュメント (`docs/history/`)
- [現状調査レポート & セキュア k8s 構成に向けた課題・方針 (2026-11-15)](docs/history/status-and-security-audit.md)
- [アーキテクチャ & セキュリティ監査ダッシュボード (HTML 版)](docs/history/architecture-overview.html)
- [システム概要](docs/history/overview.md)
- [アーキテクチャ](docs/history/architecture.md)
- [問題作成者ガイド](docs/history/challenge-author-guide.md)
- [旧デプロイ手順](docs/history/deployment.md)
- [CTFd SSO 連携仕様](docs/history/ctfd-sso-contract.md)

## ライセンス

[MIT License](LICENSE)
