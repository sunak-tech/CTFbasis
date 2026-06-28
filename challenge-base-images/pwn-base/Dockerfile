# Pwn チャレンジ用ベースイメージ (socat/xinetd で TCP 公開)
FROM ubuntu:22.04

RUN apt-get update && apt-get install -y \
    socat \
    xinetd \
    && rm -rf /var/lib/apt/lists/*

# 非rootユーザー
RUN useradd -m -s /bin/sh ctf

# xinetd 設定テンプレート
COPY xinetd.conf /etc/xinetd.d/ctf-challenge

# チャレンジバイナリの配置先
RUN mkdir -p /challenge && chown ctf:ctf /challenge

COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

EXPOSE 9999
ENTRYPOINT ["/entrypoint.sh"]
