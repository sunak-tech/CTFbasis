# CTFbasis

[English](README.md) | **日本語**

Kubernetes 上で動作する独立型 CTF チャレンジ配布・ユーザー別インスタンス管理基盤。

```text
[ CTFd (独立 VM + ctfbasis_sso) ] <-- HMAC + Redis nonce SSO --> [ CTFbasis (3 層 k3s) ]
```

CTFd をスコアボード・チーム・フラグ管理に専念させ、CTFbasis が `.tar` 直接 Push（`go-containerregistry`、`docker.sock` 不要、`@sha256` 固定）・隔離実行・動的ルーティング・TTL 自動回収を担います。

## 対応チャレンジタイプ

| タイプ | 分離単位 | 接続方式 |
|---|---|---|
| `web_shared` | 共有 Pod (`ctf-shared`) | `web-<id>.<domain>` |
| `web_private` | ユーザー別 NS (`inst-<id>`) | `inst-<id>.<domain>` |
| `pwn` | ユーザー別 NS (`inst-<id>`) | TCP NodePort (`30000-31000`) |
| `ssh` | ユーザー別 NS (`inst-<id>`) | SSH NodePort (`32000-32767`) + ワンタイム PW |
| `boot2root` | ユーザー別 NS (`inst-<id>`) | SSH NodePort (`32000-32767`) + ワンタイム PW（SUID 許可） |

## 使い方

- **作問者 (`/author/challenges`)**: 問題作成 → `docker save` した `.tar`（API 既定 `512MB`／**Cloudflare 無料 Tunnel 経由は `100MB` 上限**、超過時は `kubectl port-forward` で送信）と `internal_port` をアップロード → **公開** → CTFd 向けディープリンクをワンクリックコピー。公開済み `web_shared` への再アップロードは自動ローリング更新。なお Web 問題は `CHOWN` 剥奪のため標準 `nginx:alpine` は起動不可（`nginxinc/nginx-unprivileged:alpine` 等の非 root イメージを使用）。詳細: [作問ガイド](docs/challenge-authoring-guide.md)。
- **参加者 (`/challenges`, `/instances`)**: `web_shared` は共有 URL へ直接アクセス。個別問題は **起動**（既定 `3` 台/ユーザー、TTL 自動回収）。`/instances` から再起動・破棄可（SSH パスワードは初回のみ表示）。
- **管理者 (`/admin`)**: 統計・問題・インスタンス・ユーザー管理、ロール変更、強制破棄、手動クリーンアップ（自動回収は `CLEANUP_INTERVAL_SECONDS` 既定 `60` 秒間隔）。

## クイックスタート

### ローカル (`dev-k3d`)
前提: Docker, `k3d`, `kubectl`。手順詳細: [docs/local-k3d-verification.md](docs/local-k3d-verification.md)。

```bash
bash scripts/dev-cluster.sh
# ctfbasis-secrets 作成・api / web ビルド Push 後に適用
kubectl apply -k k8s/apps/overlays/dev-k3d
```

### 本番 (`prod-proxmox` / 3 層 k3s)
完全手順・環境変数一覧: [docs/secure-infra-blueprint.md](docs/secure-infra-blueprint.md)。

```bash
helmfile -f k8s/platform/helmfile.yaml -l stage=base sync
kubectl apply -f k8s/platform/cert-manager/internal-ca.yaml
kubectl apply -k k8s/platform/policies
# zot-htpasswd Secret 作成後
kubectl apply -f k8s/platform/zot/zot.yaml
# ctfbasis-secrets / cloudflared-token 作成後
kubectl apply -k k8s/apps/overlays/prod-proxmox
```

## セキュリティ要点

- **3 層分離**: Control-Plane / System / Challenge の専用ノード隔離（`ctf.io/pool` Taint、`ValidatingAdmissionPolicy`、`CiliumClusterwideNetworkPolicy`、PSA `baseline`、Proxmox FW）。
- **サンドボックス実行**: gVisor (`runsc`) 既定、タイプ別 `SecurityContext`、`@sha256` Digest 固定（`docker.sock` 不使用）。
- **認証・耐 DoS**: `HttpOnly; SameSite=Lax; Path=/api/auth` Refresh Cookie、Redis `--requirepass` + レート制限、CTFd SSO の Fail-Closed `nonce` リプレイ防止、インスタンス別 HMAC 資格情報コールバック。

## ディレクトリ構成

```text
CTFbasis/
├── api/                    # Go + Echo v4 API (PostgreSQL/sqlc, Redis, K8s driver)
├── web/                    # Next.js App Router + TypeScript UI
├── ctfd-plugin/            # CTFd SSO プラグイン (HMAC + nonce、CTFd DB 変更不要)
├── k8s/
│   ├── platform/           # Helmfile (Cilium, cert-manager, Traefik, Zot) & ポリシー
│   └── apps/               # Kustomize base + dev-k3d / prod-proxmox オーバーレイ
├── challenge-base-images/  # 問題用ベースイメージ (web-base, pwn-base, ssh-base)
├── scripts/                # ローカル k3d 構築 (dev-cluster.sh)
├── .github/workflows/      # CI（テスト・ビルド・kustomize）& GHCR リリース（v* タグ）
└── docs/                   # 現行ドキュメント（目次: docs/README.md）
```

## ドキュメント

- [ドキュメント一覧](docs/README.md)
- [作問ガイド](docs/challenge-authoring-guide.md)
- [CTFd SSO 連携仕様 v2](docs/ctfd-sso-contract.md)
- [CTFd SSO プラグイン](ctfd-plugin/README.md)
- [ローカル k3d 検証手順](docs/local-k3d-verification.md)
- [Cloudflare Tunnel & Access (2FA) 設定ガイド](docs/cloudflare-tunnel-guide.md)
- [Proxmox 本番セキュアインフラ設計・構築手順](docs/secure-infra-blueprint.md)
- 設定リファレンス: [.env.example](.env.example)

## ライセンス

[MIT License](LICENSE)
