# 作問ガイド（コンテナ作成・ポート・セキュリティ制約）

## 1. 問題タイプ

| タイプ | 起動単位 | 接続方式 | 用途 |
|---|---|---|---|
| `web_shared` | 全員共通 1 Pod (`ctf-shared`) | 共有 URL (`web-<id>.<domain>`) | ステートレス Web |
| `web_private` | ユーザー別 NS (`inst-<id>`) | 専用 URL (`inst-<id>.<domain>`) | 状態変更を伴う Web |
| `pwn` | ユーザー別 NS (`inst-<id>`) | `nc <host> <NodePort>` | バイナリ / TCP |
| `ssh` | ユーザー別 NS (`inst-<id>`) | `ssh ctf@<host> -p <NodePort>` + ワンタイム PW | Linux 調査 |
| `boot2root` | ユーザー別 NS (`inst-<id>`) | 同上（SUID 昇格許可） | 権限昇格 |

## 2. `internal_port` ルール

`internal_port` は **コンテナ内アプリの実待受ポート** を指定する。

- **Web (`web_shared` / `web_private`)**: 公開 URL のポート（本番 `443` / `dev-k3d` `8080`）は Traefik 側固定のため変化しない。`internal_port` は裏側の `Service -> コンテナ` 転送先のみを制御し、不一致だと `502`/`503` になる。**1024 番以上（例: `8080` / `3000`）推奨**。
- **Pwn**: 非 root (`UID 1000`) 実行のため **1024 番以上（例: `9999`）必須**。
- **SSH / Boot2Root**: `22`（`challenge-base-images/ssh-base` を `FROM`）。

## 3. タイプ別セキュリティ制約

| タイプ | 実行ユーザー | RootFS | 権限昇格 | Capability |
|---|---|---|---|---|
| `pwn` | 非 root 強制 (`1000`) | ReadOnly（`/tmp` 64Mi のみ書込可） | 禁止 | `drop: [ALL]` |
| `web_shared` / `web_private` | 既定任意（`WEB_REQUIRE_NON_ROOT=true` で非 root 強制） | 書込可 | 禁止 | `drop: [ALL]`, `add: [NET_BIND_SERVICE]` |
| `ssh` | root (`sshd`) | 書込可 | 禁止 | `drop: [ALL]`, `sshd` 最小セット |
| `boot2root` | root (`sshd`) | 書込可 | **許可** | `drop: [ALL]`, `sshd` 最小セット |

- **Web の注意点**: `CHOWN` が剥奪されるため標準 `nginx:alpine` は起動失敗する。`nginxinc/nginx-unprivileged:alpine`（`8080`）や `challenge-base-images/web-base`（`3000`）等の非 root イメージを使う。
- **厳格大会向け**: 環境変数 `WEB_REQUIRE_NON_ROOT=true`（既定 `false`）で Web 問題にも `runAsNonRoot: true` を強制可能。

## 4. 公開〜CTFd 連携手順

```bash
docker build -t my-chall:latest .
docker save my-chall:latest -o my-chall.tar   # 既定上限 512MB
```

1. `/author/challenges/new` で問題作成。
2. 編集画面で `.tar` と `internal_port` をアップロードし **公開する**（公開済み `web_shared` への再アップロードは自動ローリング更新）。
3. 編集画面の **CTFd 連携リンク**（または一覧の **CTFdリンクコピー**）から Markdown をコピーし、CTFd の問題説明欄へ貼り付ける。
