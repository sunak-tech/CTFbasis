# Web チャレンジ用ベースイメージ
# 問題作成者はこれを FROM して使う
FROM node:20-alpine

WORKDIR /app

# 非rootユーザー作成
RUN addgroup -S ctf && adduser -S ctf -G ctf

# ヘルスチェック用
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://localhost:${PORT:-3000}/health || exit 1

USER ctf
EXPOSE 3000
