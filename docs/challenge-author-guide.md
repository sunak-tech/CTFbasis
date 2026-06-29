# 問題作成者ガイド

> **注意**: このガイドは設計意図と将来の運用フローをまとめたものです。
> チャレンジ登録 API・Web GUI はまだ実装途中です。現時点で「実装済み」と明記していない手順は動作しません。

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

## SSH チャレンジの認証情報について

SSH 専用インスタンスは、コンテナ起動時に自動でランダムパスワードを生成し、Internal API 経由で CTFbasis に登録します。問題作成者がパスワードを設定する必要はありません。参加者はインスタンス取得後に表示されるパスワードで SSH 接続します。

```
コンテナ起動
    ↓
entrypoint.sh がランダムパスワード生成
    ↓
POST /internal/instances/:id/credentials で API に通知
    ↓
参加者の画面にパスワードが表示される
```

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
