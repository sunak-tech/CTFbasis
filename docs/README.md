# CTFbasis Documentation

概要・クイックスタートは [README.md](../README.md) / [README.ja.md](../README.ja.md) を参照。

| ドキュメント | 対象 | 内容 |
|---|---|---|
| [challenge-authoring-guide.md](challenge-authoring-guide.md) | 作問者・運営 | タイプ別仕様、`internal_port`・非 root 制約、`docker save`〜公開・CTFd リンク |
| [ctfd-sso-contract.md](ctfd-sso-contract.md) | 開発・運営 | CTFd SSO v2（HMAC-SHA256、Redis `nonce`、Cookie、`?next=`） |
| [../ctfd-plugin/README.md](../ctfd-plugin/README.md) | 運営 | CTFd 独立 VM 向け公式プラグイン（`ctfbasis_sso`）の導入・テスト |
| [local-k3d-verification.md](local-k3d-verification.md) | 開発・検証 | 擬似 3 層 `k3d`（`dev-k3d`）構築・デプロイ・境界テスト |
| [cloudflare-tunnel-guide.md](cloudflare-tunnel-guide.md) | インフラ・運営 | Cloudflare Tunnel 2 本構成・Public Hostname・`admin.*` Access 2FA 設定手順 |
| [secure-infra-blueprint.md](secure-infra-blueprint.md) | インフラ | 本番 Proxmox VE 4 VM + 3 層 k3s 設計・FW・2 段階 Helmfile Runbook・環境変数 |

```text
[ CTFd (独立 VM + ctfbasis_sso) ] ── HMAC + Redis nonce SSO ──▶ [ CTFbasis (3 層 k3s) ]
                                                                   ├─ System    : api, web, postgres, redis, zot, traefik
                                                                   └─ Challenge : gVisor + PSA baseline + NP / VAP / CCNP
```
