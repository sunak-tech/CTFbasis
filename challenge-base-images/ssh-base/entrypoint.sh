#!/bin/bash
# 起動時にランダムパスワードを生成して API に通知する
set -e

PASSWORD=$(tr -dc 'a-zA-Z0-9' < /dev/urandom | head -c 16)
echo "ctf:${PASSWORD}" | chpasswd

echo "[*] SSH challenge starting..."
echo "[*] Instance ID: ${INSTANCE_ID:-unknown}"

# API に認証情報を通知
if [ -n "${INSTANCE_ID}" ] && [ -n "${INTERNAL_API_URL}" ]; then
    curl -s -X POST "${INTERNAL_API_URL}/internal/instances/${INSTANCE_ID}/credentials" \
      -H "Content-Type: application/json" \
      -H "X-Internal-Token: ${INTERNAL_API_TOKEN}" \
      -d "{\"username\": \"ctf\", \"password\": \"${PASSWORD}\"}" \
      && echo "[*] Credentials registered."
fi

exec /usr/sbin/sshd -D -e
