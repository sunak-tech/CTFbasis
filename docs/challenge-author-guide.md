# 問題作成者ガイド

## チャレンジの登録手順

1. 管理パネルにログインする
2. 「New Challenge」からチャレンジを作成する
3. チャレンジタイプを選択する
4. Docker イメージまたは Compose ファイルをアップロードする
5. 公開ポート・TTL・リソース制限を設定する
6. 「Publish」で公開する

## チャレンジタイプの選び方

| タイプ | いつ使う |
|---|---|
| Web 共通 | 普通の Web 問、全員同一環境でよい |
| Web 専用 | RCE, SSRF, Race Condition など状態が壊れる問題 |
| Pwn TCP | 標準入出力バイナリの TCP 公開 |
| SSH 権限昇格 | SSH ログインして root を取る問題 |
| Boot2Root | ファイルシステム全体が必要な問題 |

## ベースイメージ

各タイプ向けのベースイメージを用意しています。

```dockerfile
# Web チャレンジ
FROM registry.internal/ctfbasis/web-base:latest

# Pwn チャレンジ
FROM registry.internal/ctfbasis/pwn-base:latest
COPY ./chall /challenge/run.sh

# SSH チャレンジ
FROM registry.internal/ctfbasis/ssh-base:latest
# 問題ファイルを配置するだけ
COPY ./flag /flag
COPY ./suid-binary /usr/local/bin/vuln
```

## セキュリティ制約

以下の Compose / Dockerfile 設定は拒否されます。

- `privileged: true`
- `network_mode: host`
- `pid: host`
- ホストへの bind mount
- `restart: always`（TTL 管理のため）
