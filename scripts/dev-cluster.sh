#!/bin/bash
# k3d でローカル開発クラスタを起動する
set -e

CLUSTER_NAME="ctfbasis-dev"

# k3d が入っていなければインストール案内
if ! command -v k3d &> /dev/null; then
    echo "[ERROR] k3d が見つかりません。以下でインストールしてください:"
    echo "  curl -s https://raw.githubusercontent.com/k3d-io/k3d/main/install.sh | bash"
    exit 1
fi

# 既存クラスタが動いていたら停止確認
if k3d cluster list | grep -q "${CLUSTER_NAME}"; then
    echo "[INFO] 既存クラスタ '${CLUSTER_NAME}' が見つかりました。削除して再作成しますか? (y/N)"
    read -r answer
    if [[ "${answer}" =~ ^[Yy]$ ]]; then
        k3d cluster delete "${CLUSTER_NAME}"
    else
        echo "[INFO] 既存クラスタを起動します..."
        k3d cluster start "${CLUSTER_NAME}"
        exit 0
    fi
fi

echo "[INFO] k3d クラスタ '${CLUSTER_NAME}' を作成中..."

k3d cluster create "${CLUSTER_NAME}" \
    --port "80:80@loadbalancer" \
    --port "443:443@loadbalancer" \
    --port "30000-31000:30000-31000@loadbalancer" \
    --port "32000-32767:32000-32767@loadbalancer" \
    --agents 1

echo "[INFO] クラスタ作成完了！"
echo ""
echo "確認:"
kubectl get nodes
echo ""
echo "Traefik の確認:"
kubectl get pods -n kube-system | grep traefik
