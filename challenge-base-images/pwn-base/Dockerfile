# Pwn チャレンジ用ベースイメージ (非 root socat で TCP 公開)
FROM ubuntu:22.04

RUN apt-get update && apt-get install -y --no-install-recommends \
    socat \
    && rm -rf /var/lib/apt/lists/*

# 非 root ユーザー (UID/GID 1000:1000 を明示固定)
RUN groupadd -g 1000 ctf && useradd -u 1000 -g 1000 -m -s /bin/sh ctf

# チャレンジバイナリの配置先
RUN mkdir -p /challenge && chown ctf:ctf /challenge

COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

USER 1000:1000

EXPOSE 9999
ENTRYPOINT ["/entrypoint.sh"]
