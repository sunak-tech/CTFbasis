# CTFbasis

[English](README.md) | **日本語**

Kubernetes 上で動作する独立型 CTF チャレンジ配布・インスタンス管理基盤です。

> **ステータス:** 開発中（ローカル `k3d` で実機 E2E 検証済み・[CTFd SSO プラグイン](ctfd-plugin/README.md)同梱済み。本番 Proxmox VE 構築は今後実施予定）

## 概要

CTFd を「スコアボード・フラグ受付・チーム管理」に専念させ（独立 VM 構成）、CTFbasis がチャレンジの配布と実行環境を一手に担います。
問題作成者が `docker save` した `.tar` をアップロードするだけで、`go-containerregistry` による直接 Push（`docker.sock` 不要・`@sha256` Digest 固定）・サブドメイン/NodePort 払い出し・TTL 自動回収までを自動化します。

```text
[ CTFd (独立 VM) ]  <-- HMAC + Redis nonce SSO -->  [ CTFbasis (3層 k3s) ]
```

## 対応チャレンジタイプ

| タイプ | 分離単位 | 接続方式 |
|---|---|---|
| `web_shared` | 全員共通 1 Pod (`ctf-shared`) | サブドメイン URL (`web-<id>.<domain>`) |
| `web_private` | ユーザー別 Namespace (`inst-<id>`) | サブドメイン URL (`inst-<id>.<domain>`) |
| `pwn` | ユーザー別 Namespace (`inst-<id>`) | TCP NodePort (`30000-31000`) |
| `ssh` | ユーザー別 Namespace (`inst-<id>`) | SSH NodePort (`32000-32767`) + ワンタイム PW |
| `boot2root` | ユーザー別 Namespace (`inst-<id>`) | SSH NodePort (`32000-32767`) + ワンタイム PW（SUID 許可） |

## 使い方（ロール別）

### 1. 作問者（`/author/challenges`）
1. 問題イメージをビルドして tar 化します（`docker save my-chall:latest -o my-chall.tar`、既定上限 `512MB`）。
2. 問題を作成し（タイプ・CPU/メモリ/TTL・任意で `runtime_class`: 既定 / `gvisor` / `runc` / `kata`）、`.tar` とコンテナ内待受ポート（`internal_port`）をアップロードして **公開** します。
   - 公開済みの `web_shared` へ再アップロードすると、稼働中 Pod / Service が自動ローリング更新されます。
   - 非 root 制約やポートの注意点は [作問ガイド](docs/challenge-authoring-guide.md) を参照してください。

### 2. 参加者（`/challenges`, `/instances`）
- **`web_shared`**: 詳細画面の共有 URL からそのままアクセス（同時起動数上限にカウントされません）。
- **`web_private` / `pwn` / `ssh` / `boot2root`**: **起動** ボタンで専用インスタンスを生成（既定上限: 1 ユーザー `3` 台）。SSH 資格情報は自動取得され初回のみ表示されます。`/instances` から **再起動**・**破棄** が可能です。

### 3. 管理者（`/admin`）
- 統計サマリー・全問題・全インスタンス・全ユーザーを一元管理できます。
- ユーザーロール変更（`player` / `author` / `admin`）および任意インスタンスの **強制破棄** が可能です。
- **自動クリーンアップ**: バックグラウンドワーカーが `CLEANUP_INTERVAL_SECONDS`（既定 `60` 秒）ごとに期限切れインスタンスと孤児 `inst-*` Namespace を自動回収します。`/admin` の **Cleanup** ボタンは即時実行したいときの手動トリガーです。

## クイックスタート

### ローカル開発（`dev-k3d`）
前提: Docker, `k3d`, `kubectl`

```bash
# 1. 擬似 3 層 k3d クラスタ + ローカルレジストリ (k3d-ctfbasis-reg:5000) を起動
bash scripts/dev-cluster.sh

# 2. ctfbasis-secrets を作成し（手順は検証ガイド参照）、api / web をビルド・Push して適用
kubectl apply -k k8s/apps/overlays/dev-k3d
```

Secret 作成・イメージビルド・セキュリティ境界テストの詳細は [ローカル k3d 検証ガイド](docs/local-k3d-verification.md) を参照してください。

### 本番構築（`prod-proxmox` / 3 層 k3s）
`k8s/platform/`（2 段階 Helmfile + ポリシー）と `k8s/apps/overlays/prod-proxmox`（Kustomize）で構築します。

```bash
# Stage 1: 基盤アドオン (Cilium / cert-manager / Traefik)
helmfile -f k8s/platform/helmfile.yaml -l stage=base sync

# 内部 CA・Zot htpasswd Secret・セキュリティポリシー適用
kubectl apply -f k8s/platform/cert-manager/internal-ca.yaml
kubectl apply -k k8s/platform/policies

# Stage 2: Zot OCI Registry (TLS + RBAC)
helmfile -f k8s/platform/helmfile.yaml -l stage=registry sync

# アプリ本体適用（ctfbasis-secrets / cloudflared-token 作成後）
kubectl apply -k k8s/apps/overlays/prod-proxmox
```

拡張監視（Prometheus/Loki/Tetragon）および ArgoCD は任意オプションとし、標準は超軽量構成（`metrics-server` + `/admin` + Cilium Hubble）です。完全手順は [3 層 Proxmox セキュアインフラ詳細設計書 & Runbook](docs/secure-infra-blueprint.md) を参照してください。

## 主な環境変数

全項目は [.env.example](.env.example) および [k8s/apps/base/challenge-api.yaml](k8s/apps/base/challenge-api.yaml) を参照してください。

| 変数名 | 既定値 | 説明 |
|---|---|---|
| `DEBUG` | `false` | 本番は `false` 必須（32バイト未満・プレースホルダ値のシークレットを拒否） |
| `COOKIE_SECURE` | `!DEBUG` | `HttpOnly` Refresh Cookie の `Secure` 属性（ローカル HTTP は `false`、本番 HTTPS は `true`） |
| `ALLOW_SELF_REGISTER` | `true`（本番 `false`） | `/api/auth/register` および登録画面の有効/無効 |
| `DEFAULT_TTL_SECONDS` | `1800` | インスタンス既定有効期間（秒） |
| `CLEANUP_INTERVAL_SECONDS` | `60` | 期限切れインスタンス・孤児 Namespace 自動回収の実行間隔（秒） |
| `MAX_INSTANCES_PER_USER` | `3` | 1 ユーザーあたりの最大同時起動インスタンス数 |
| `MAX_TOTAL_INSTANCES` | `100` | クラスタ全体の最大同時稼働インスタンス数（`0` で無制限） |
| `RATE_LIMIT_AUTH_PER_MIN` / `_SPAWN_PER_MIN` | `20` / `10` | Redis ベースの 1 分あたりレート制限（`0` で無効） |
| `DEFAULT_RUNTIME_CLASS` | `gvisor` | 既定のサンドボックス RuntimeClass（`gvisor` / `runc` / `kata` / `none`） |
| `WEB_REQUIRE_NON_ROOT` | `false` | `true` にすると Web 問題にも `runAsNonRoot: true` を強制（厳格な大会向け） |
| `CTFD_SSO_SECRET` | `""` | CTFd SSO 用共有 HMAC シークレット（空文字で SSO 無効） |

## セキュリティ設計の要点

- **3 層ノード分離**: Control-Plane / System / Challenge の専用ノード分離（`ctf.io/pool` Taint + `ValidatingAdmissionPolicy` + `CiliumClusterwideNetworkPolicy` + PSA `baseline`）。
- **サンドボックス実行**: gVisor (`runsc`) 既定、タイプ別 `SecurityContext`、`docker.sock` 不使用の OCI 直接 Push（`@sha256` Digest 固定）。
- **認証・耐 DoS**: `HttpOnly; SameSite=Lax; Path=/api/auth` Refresh Cookie、JWT `token_type` 検証、Redis `--requirepass` + レート制限、CTFd SSO の Fail-Closed `nonce` リプレイ防止、インスタンス別 HMAC 資格情報コールバック。

## ディレクトリ構成

```text
CTFbasis/
├── api/                    # Backend API (Go + Echo v4, PostgreSQL/sqlc, Redis, K8s driver)
├── web/                    # Frontend UI (Next.js App Router + TypeScript)
├── ctfd-plugin/            # CTFd 側 SSO プラグイン (HMAC + nonce 署名・CTFd DB 変更不要)
├── k8s/
│   ├── platform/           # Helmfile (Cilium, cert-manager, Traefik, Zot) & ポリシー
│   └── apps/               # Kustomize base + dev-k3d / prod-proxmox オーバーレイ
├── challenge-base-images/  # 問題用ベースイメージ (web-base, pwn-base, ssh-base)
├── scripts/                # ローカル k3d 構築スクリプト (dev-cluster.sh)
├── .github/workflows/      # GitHub Actions CI (go vet/test -race, sqlc diff, next build, kustomize)
└── docs/                   # 現行ドキュメント（旧資料は docs/history/）
```

## ドキュメント

- [作問ガイド（コンテナ作成・ポート・セキュリティ制約）](docs/challenge-authoring-guide.md)
- [ローカル k3d 検証ガイド](docs/local-k3d-verification.md)
- [3 層 Proxmox セキュアインフラ詳細設計書 & 段階構築 Runbook](docs/secure-infra-blueprint.md)
- [CTFd SSO 連携仕様 v2（nonce + HttpOnly Cookie）](docs/ctfd-sso-contract.md)
- [CTFd SSO プラグイン導入ガイド](ctfd-plugin/README.md)
- [リポジトリ横断 整合性・リスク監査レポート](docs/repo-consistency-audit-2026-12-11.md)

## ライセンス

[MIT License](LICENSE)
