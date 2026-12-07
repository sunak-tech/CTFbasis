# 問題作成者ガイド

> **注意**: このガイドは設計意図と将来の運用フローをまとめたものです。
> チャレンジ登録 API・Web GUI はまだ実装途中です。現時点で「実装済み」と明記していない手順は動作しません。
>
> ⚠️ **[2026-11-15 注記] 現在の実装状況に関する補足：**
> - 問題作成者向けの Web GUI（`/author/challenges`）および登録・編集・tar アップロード・公開/非公開 API は**実装済み**です（Compose 定義のアップロードは非対応で、`docker save` した `.tar` ファイルのみ対応）。
> - 「チャレンジタイプの選び方」の表で `Pwn TCP` が「共通」となっていますが、実際の実装ではユーザーごとの専用インスタンス（`inst-<instanceID>` + NodePort）として動作します。
> - 詳細は [status-and-security-audit.md](status-and-security-audit.md) を参照してください。

## authorアカウントの作成（実装済み）

CTFbasisにはauthor専用の登録フローは無い。以下の手順でauthor権限を得る。

1. `/register`（フロントエンド）または`POST /api/auth/register`で通常のplayerアカウントを作成する。
2. 既存のadminアカウントが、以下のように`PATCH /api/admin/users/:id/role`を叩いてplayerをauthorに昇格させる（管理画面は無いためAPI直叩き）。

```
curl -X PATCH https://<api>/api/admin/users/<user-id>/role \
  -H "Authorization: Bearer <adminのaccess_token>" \
  -H "Content-Type: application/json" \
  -d '{"role": "author"}'
```

3. 昇格後、対象ユーザーは再ログイン（またはトークンrefresh）することで新しい`role`が反映される。

## チャレンジの登録手順（設計）

1. 管理パネルにログインする
2. 「New Challenge」からチャレンジを作成し、タイプを選択する
3. Dockerfile からビルドしたイメージ、または Compose 定義をアップロードする
4. 公開ポート・TTL・リソース制限を設定する
5. 「Publish」で公開する → アクセスリンクが生成される

## チャレンジタイプの選び方

| タイプ | いつ使う | インスタンス |
|---|---|---|
| Web 共通 | 普通の Web 問。全員同一環境でよい | 共通 1 台 |
| Web 専用 | RCE, SSRF, Race Condition など状態が壊れる問題 | ユーザーごと |
| Pwn TCP | 標準入出力バイナリの TCP 公開 | 共通（socat/xinetd でプロセス分離） |
| SSH 権限昇格 | SSH ログインして root を取る問題 | ユーザーごと |
| Boot2Root | ファイルシステム全体が必要な問題 | ユーザーごと |

## ベースイメージ

`challenge-base-images/` 以下に各タイプ向けのベースイメージを用意しています。
自前の Dockerfile でこれらを `FROM` することで、SSHd 設定・socat ラッパー・entrypoint スクリプトの記述を省略できます。

```dockerfile
# Web チャレンジ
FROM registry.ctf-system.svc.cluster.local:5000/ctfbasis/web-base:latest
COPY ./app /app

# Pwn チャレンジ
FROM registry.ctf-system.svc.cluster.local:5000/ctfbasis/pwn-base:latest
COPY ./chall /challenge/chall

# SSH チャレンジ（権限昇格・Boot2Root）
FROM registry.ctf-system.svc.cluster.local:5000/ctfbasis/ssh-base:latest
COPY ./flag /flag
COPY ./suid-binary /usr/local/bin/vuln
```

> ベースイメージ自体はまだビルド・push されていません。`challenge-base-images/` の Dockerfile を確認してください。

## SSH / Boot2Root チャレンジの実装要件（重要）

`ssh` / `boot2root` タイプは per-user Namespace + Kubernetes **NodePort** でコンテナの `internal_port` に**素の TCP を直結**する方式で公開されます（`api/internal/runtime/k8s/driver.go` の `spawnSSH`）。CTFbasis 側は SSH プロトコルを解釈する中継やゲートウェイ（[ContainerSSH](https://containerssh.io/) のような別プロセス経由の認証・プロキシ構成など）を一切デプロイしません。そのため:

- **コンテナ自身が sshd（openssh-server 等）を内蔵し、`internal_port` で直接 SSH 待ち受けする**必要があります。`challenge-base-images/ssh-base` を `FROM` するのが最も簡単です。
- `containerssh/agent` のような「別プロセスが exec で入ってくる」前提のエージェントイメージは**単体では動作しません**（コンテナ内に SSH サーバーが存在しないため、NodePort に繋いでも `Connection refused` になります）。
- `internal_port` は sshd が実際に listen しているポート（通常 `22`）と一致させてください。

問題作成者が独自の Dockerfile を書く場合も、必ず `sshd` をフォアグラウンドで起動する `CMD`/`ENTRYPOINT`（例: `CMD ["/usr/sbin/sshd", "-D", "-e"]`）で終わるようにしてください。

### 認証情報の渡し方は2パターンあります

**パターンA: ランダムパスワード（`ssh-base` のデフォルト、推奨）**

`challenge-base-images/ssh-base/entrypoint.sh` を使うと、コンテナ起動時に自動でランダムパスワードを生成し、Internal API 経由で CTFbasis に登録します。問題作成者がパスワードを設定する必要はありません。参加者はインスタンス取得後に表示されるパスワードで SSH 接続します。

```
コンテナ起動
    ↓
entrypoint.sh がランダムパスワード生成
    ↓
INSTANCE_ID / INTERNAL_API_URL / INTERNAL_API_TOKEN を使って
POST /internal/instances/:id/credentials で API に通知
    ↓
参加者の画面（GetInstance の初回レスポンス）にパスワードが表示される
```

この3つの環境変数（`INSTANCE_ID`/`INTERNAL_API_URL`/`INTERNAL_API_TOKEN`）は `SpawnInstance` 実行時に CTFbasis が自動でコンテナに注入します。作成者側で用意する必要はありません。

**パターンB: 固定クレデンシャル（権限昇格・Boot2Root 問題向け）**

「まず低権限ユーザーでログインさせ、そこから root を取らせる」タイプの問題では、ユーザー名・パスワードを Dockerfile 内に固定で焼き込み、問題文（CTFd 側の説明文）に直接記載しても構いません。この場合 Internal API への通知は不要で、`RegisterInstanceCredentials` が一度も呼ばれなくてもエラーにはなりません（`GetInstance` は資格情報が無ければ何も返さず正常応答します）。

## セキュリティ制約

以下の設定を含む Dockerfile / Compose は**拒否**されます（未実装：将来バリデーションで弾く予定）。

- `privileged: true`
- `network_mode: host`
- `pid: host`
- ホストへの bind mount (`/` や `/etc` など)
- `restart: always`（TTL 管理のため）

## リソース制限（デフォルト値）

インスタンスには以下のリソース制限が自動適用されます。

| リソース | 上限 | 要求 |
|---|---|---|
| CPU | 500m | 100m |
| Memory | 256 Mi (Web) / 512 Mi (SSH) | 64 Mi / 128 Mi |

登録時に上書き可能な予定です（未実装）。
