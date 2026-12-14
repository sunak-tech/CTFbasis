#!/bin/bash
# 起動時にランダムパスワードを生成して API に通知する
set -e

PASSWORD=$(tr -dc 'a-zA-Z0-9' < /dev/urandom | head -c 16)
echo "ctf:${PASSWORD}" | chpasswd

echo "[*] SSH challenge starting..."
echo "[*] Instance ID: ${INSTANCE_ID:-unknown}"

# API に認証情報を通知（新 Namespace の NetworkPolicy / DNS 反映待ちに備えてリトライする）
if [ -n "${INSTANCE_ID}" ] && [ -n "${INTERNAL_API_URL}" ]; then
    if curl -fsS --retry 10 --retry-delay 1 --retry-max-time 30 --retry-all-errors \
      -X POST "${INTERNAL_API_URL}/internal/instances/${INSTANCE_ID}/credentials" \
      -H "Content-Type: application/json" \
      -H "X-Internal-Token: ${INTERNAL_API_TOKEN}" \
      -d "{\"username\": \"ctf\", \"password\": \"${PASSWORD}\"}" ; then
      echo "[*] Credentials registered."
    else
      echo "[!] Failed to register credentials with ${INTERNAL_API_URL}" >&2
    fi
fi

# sshd プロセスにトークンを残さない（/proc/1/environ 漏洩防止）
unset INTERNAL_API_TOKEN

exec /usr/sbin/sshd -D -e
