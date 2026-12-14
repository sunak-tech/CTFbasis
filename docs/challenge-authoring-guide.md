# CTFbasis 作問ガイド（コンテナ作成・ポート・セキュリティ制約）

本ドキュメントは、CTFbasis へ問題コンテナ（`docker save` の `.tar`）をアップロード・公開する作問者および大会運営者向けのガイドです。

---

## 1. 問題タイプ一覧と特徴

| タイプ | 起動方式 | 参加者への公開形式 | 主な用途 |
|---|---|---|---|
| `web_shared` | 公開時に全参加者共通の 1 Pod を起動（`ctf-shared`） | 共有 URL (`https://web-<id>.<BASE_DOMAIN>`) | ステートレスな Web 問題 |
| `web_private` | 参加者ごとに専用 Namespace + Pod を起動 | 専用 URL (`https://inst-<id>.<BASE_DOMAIN>`) | DB 改ざん・状態変更を伴う Web 問題 |
| `pwn` | 参加者ごとに専用 Namespace + Pod を起動 | `nc <CONNECT_HOST> <NodePort>` | バイナリ・TCP サービス問題 |
| `ssh` | 参加者ごとに専用 Namespace + Pod を起動 | `ssh ctf@<CONNECT_HOST> -p <NodePort>` + ワンタイム PW | Linux 操作・一般権限調査問題 |
| `boot2root` | 参加者ごとに専用 Namespace + Pod を起動 | `ssh ctf@<CONNECT_HOST> -p <NodePort>` + ワンタイム PW | 権限昇格（SUID / sudo 等）問題 |

---

## 2. `internal_port` とポート制限のルール

`internal_port` は **コンテナ内で問題アプリが実際に待ち受けるポート番号** を指定します。

- **Web (`web_shared` / `web_private`)**:
  - 参加者に表示される URL のポート（本番 443 / ローカル `dev-k3d` 8080）は Traefik の入口ポートであり、**`internal_port` を変更しても公開 URL のポート自体は変わりません**。
  - `internal_port` は裏側の `Service (port 80) -> コンテナ (targetPort: internal_port)` の転送先のみを決めます。コンテナの実際の待受ポートと不一致だと `502` / `503` になります。
  - **推奨ポート**: 非 root 実行との互換性のため **1024 番以上（例: `8080` / `3000` / `5000`）** を推奨します。
- **Pwn (`pwn`)**:
  - コンテナは非 root（UID `1000`）で実行されるため、**1024 番以上（例: `9999`）** で待ち受けてください（特権ポート 1〜1023 は bind 不可）。
- **SSH / Boot2Root (`ssh` / `boot2root`)**:
  - 標準では `22` を指定します（`challenge-base-images/ssh-base` を `FROM` してください）。

---

## 3. コンテナのセキュリティ制約（タイプ別）

CTFbasis は実行環境を保護するため、問題タイプごとに Kubernetes の `SecurityContext` を強制適用します。

| タイプ | 実行ユーザー | RootFS | Privilege Escalation | Capability |
|---|---|---|---|---|
| `pwn` | **非 root 強制 (`UID 1000`)** | **ReadOnly**（`/tmp` のみ 64Mi 書込可） | 禁止 | `drop: [ALL]` |
| `web_shared` / `web_private` | 既定は任意（`WEB_REQUIRE_NON_ROOT=true` で非 root 強制） | 書込可 | 禁止 | `drop: [ALL]`, `add: [NET_BIND_SERVICE]` |
| `ssh` | root 起動（`sshd` 用） | 書込可 | 禁止 | `drop: [ALL]`, `sshd` 最小セットのみ |
| `boot2root` | root 起動（`sshd` 用） | 書込可 | **許可**（SUID 昇格用） | `drop: [ALL]`, `sshd` 最小セットのみ |

### Web 問題でハマりやすいポイント（`nginx:alpine` の `chown` エラー）
- Web コンテナは `capabilities.drop: ["ALL"]` で `CHOWN` 権限を剥奪して起動します。
- そのため標準の `nginx:alpine`（起動時に root で `chown /var/cache/nginx/...` を実行）は `Operation not permitted` で `CrashLoopBackOff`（503）になります。
- **推奨ベースイメージ**:
  - 静的サイト / リバースプロキシ: `nginxinc/nginx-unprivileged:alpine`（非 root・port `8080`）
  - Node.js Web アプリ: `challenge-base-images/web-base`（非 root `ctf` ユーザー・port `3000`）
  - Python / Go 等: `Dockerfile` で非 root ユーザーを作成し、`USER 1000` + ポート `8080` 等で待ち受ける構成

---

## 4. 運営者向け環境変数：`WEB_REQUIRE_NON_ROOT`

- **環境変数**: `WEB_REQUIRE_NON_ROOT`
- **既定値**: `false`（一般の大会や学習用途で、`USER` 指定を忘れた一般的な Web 問題 Dockerfile でも動作しやすくするため）
- **厳格な大会での運用**:
  - 外部参加者が多い公開大会・高い隔離強度が求められる大会では、**`WEB_REQUIRE_NON_ROOT="true"`** に設定してください。
  - `true` の場合、`web_shared` / `web_private` にも `runAsNonRoot: true` が強制され、Dockerfile で非 root `USER` が指定されていないイメージは Kubernetes 側で起動が拒否されます。

---

## 5. 問題イメージのビルドとアップロード手順

```bash
# 1. イメージをビルド
docker build -t my-web-chall:latest .

# 2. docker save で tar を作成（上限: 既定 512MB）
docker save my-web-chall:latest -o my-web-chall.tar
```

1. ポータルへ `author` または `admin` アカウントでログインし、**Author → 新規作成** から問題メタデータを作成する。
2. 問題編集画面の **Artifact アップロード** で `my-web-chall.tar` と `internal_port` を入力してアップロードする。
3. **公開する** をクリックする（`web_shared` は公開後に別イメージ／ポートを再アップロードすると稼働中の Pod / Service が自動でローリング更新されます）。
4. 編集画面の **CTFd 連携リンク** セクション（または問題一覧の「CTFdリンクコピー」ボタン）から Markdown スニペットをコピーし、CTFd の問題説明欄へそのまま貼り付けます。
