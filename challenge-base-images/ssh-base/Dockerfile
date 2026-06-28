# SSH 権限昇格チャレンジ用ベースイメージ
FROM ubuntu:22.04

RUN apt-get update && apt-get install -y \
    openssh-server \
    curl \
    sudo \
    && rm -rf /var/lib/apt/lists/*

# sshd に必要なディレクトリ
RUN mkdir -p /run/sshd

# ctf ユーザー (ログイン用)
RUN useradd -m -s /bin/bash ctf

# root ログイン無効、パスワード認証有効
RUN sed -i 's/#PermitRootLogin.*/PermitRootLogin no/' /etc/ssh/sshd_config && \
    sed -i 's/#PasswordAuthentication.*/PasswordAuthentication yes/' /etc/ssh/sshd_config && \
    sed -i 's/PasswordAuthentication no/PasswordAuthentication yes/' /etc/ssh/sshd_config

# entrypoint でパスワードを動的生成して sshd を起動
COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

EXPOSE 22
ENTRYPOINT ["/entrypoint.sh"]
