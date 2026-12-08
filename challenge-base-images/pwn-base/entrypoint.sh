#!/bin/sh
set -eu

# 非 root ユーザー (UID 1000:1000) のまま socat で TCP 接続を待ち受ける
exec socat -T "${SOCAT_TIMEOUT:-60}" "TCP-LISTEN:${CHALLENGE_PORT:-9999},reuseaddr,fork,max-children=${SOCAT_MAX_CHILDREN:-16}" "EXEC:${CHALLENGE_CMD:-/challenge/run.sh},stderr"
