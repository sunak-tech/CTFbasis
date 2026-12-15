# Cloudflare Tunnel & Access (2FA) 設定ガイド

CTFbasis（k3s 側）と CTFd（独立 VM 側）を Cloudflare Tunnel で公開し、`admin.example.org` だけ Cloudflare Access で 2FA 保護するためのダッシュボード設定手順。

## 1. 全体構成（Tunnel 2 本 + DNS Only 1 件）

k3s 側の `cloudflared`（[cloudflared.yaml](../k8s/apps/overlays/prod-proxmox/cloudflared.yaml)）はクラスタ内で Pod として稼働するため、`portal.*`・`admin.*`・`*.challs-xxx.com` は **すべて同一の Traefik Service** へ転送する。Traefik が元の `Host` と `/api` を判定して各サービスへ振り分ける。

```text
[Tunnel 1: ctfbasis-k3s]  (k3s-sys-01 上の cloudflared Pod)
  ├── portal.example.org   ──▶ http://traefik.kube-system.svc.cluster.local:80
  ├── admin.example.org    ──▶ http://traefik.kube-system.svc.cluster.local:80  ★ Access 2FA
  └── *.challs-xxx.com     ──▶ http://traefik.kube-system.svc.cluster.local:80

[Tunnel 2: ctfd-vm]       (CTFd VM 上の cloudflared)
  └── ctf.example.org      ──▶ http://ctfd:8000 (Compose) / http://localhost:8000 (ホスト常駐)

[DNS Only (グレー雲 / Tunnel 不使用)]
  └── play.challs-xxx.com  ──▶ A レコード (グローバル IP) ─▶ ルーター PF ─▶ k3s-chall-01
```

## 2. Tunnel 1 (`ctfbasis-k3s`) 設定

1. Zero Trust → **Networks → Tunnels → Create a tunnel**（`Cloudflared`、`ctfbasis-k3s`）で作成し、トークンを k3s Secret へ登録：
   ```bash
   kubectl -n ctf-system create secret generic cloudflared-token \
     --from-literal=TUNNEL_TOKEN='eyJh...' \
     --dry-run=client -o yaml | kubectl apply -f -
   ```
2. **Public Hostname** タブで以下 3 件を追加（Type: `HTTP`、Path はすべて空）：

| Subdomain | Domain | Service URL |
|---|---|---|
| `portal` | `example.org` | `http://traefik.kube-system.svc.cluster.local:80` |
| `admin` | `example.org` | `http://traefik.kube-system.svc.cluster.local:80` |
| `*` | `challs-xxx.com` | `http://traefik.kube-system.svc.cluster.local:80` |

## 3. Tunnel 2 (`ctfd-vm`) & Pwn/SSH DNS 設定

- **CTFd (`ctf.example.org`)**: 別 Tunnel を作成し `http://ctfd:8000`（同一 Compose ネットワーク）または `http://localhost:8000` へ転送。CTFd 側環境変数に `REVERSE_PROXY=true` を設定する。
- **Pwn / SSH (`play.challs-xxx.com`)**: Cloudflare DNS で A レコード（**DNS only / グレー雲**）を作成（完全一致の `play` が `*` より優先される）。ルーターで `TCP 30000-31000`, `32000-32767` → `k3s-chall-01` へ転送する。

## 4. `admin.example.org` への Cloudflare Access（2FA）設定

無料枠で **50 ユーザーまで** 利用可能。追加 IdP なしでも標準の **One-time PIN（メール認証コード）** で即 2FA 化できる。

1. Zero Trust → **Access → Applications → Add an application → Self-hosted**
2. Domain に Subdomain `admin` / Domain `example.org` を指定し、**Path は空（ホスト全体保護）** にする。
3. Policy で Action `Allow`、Include に運営・作問者の `Emails`（または GitHub / Google IdP）を登録する。

## 5. 注意点

- **100 MB アップロード上限（無料プラン）**: 100 MB 超の `.tar` を `admin.example.org` 経由でアップロードすると Cloudflare Edge で `413` になる。100 MB 超の巨大イメージのみ管理端末から `kubectl -n ctf-system port-forward svc/challenge-api 8080:8080` 経由で `-H "Host: admin.example.org"` を付けて送信する。
- **1 階層ワイルドカード制約**: Cloudflare 無料 Universal SSL は `*.challs-xxx.com`（1 階層）まで。Web 問題は `web-<id>.challs-xxx.com` / `inst-<id>.challs-xxx.com` の 1 階層で発行されるためそのまま HTTPS 化される。
- **CTFd ↔ CTFbasis の別オリジン SSO**: `ctf.example.org` → `portal.example.org/sso` は `fetch` ではなく通常の `302` ブラウザ遷移で署名付きパラメータを渡し、以降は `portal.example.org` 同一オリジン内で `/api/auth/sso/ctfd` 呼び出しと First-Party Cookie 設定を行うため、CORS やサードパーティ Cookie ブロックの影響を受けない。
