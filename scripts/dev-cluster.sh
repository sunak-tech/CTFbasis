#!/bin/bash
# k3d でローカル擬似 3 層開発クラスタ（Control-Plane / System / Challenge）を起動する
set -euo pipefail

CLUSTER_NAME="ctfbasis-dev"
REGISTRY_NAME="ctfbasis-reg"
REGISTRY_PORT="5000"

# k3d が入っていなければインストール案内
if ! command -v k3d &> /dev/null; then
    echo "[ERROR] k3d が見つかりません。以下でインストールしてください:"
    echo "  curl -s https://raw.githubusercontent.com/k3d-io/k3d/main/install.sh | bash"
    exit 1
fi

if ! command -v kubectl &> /dev/null; then
    echo "[ERROR] kubectl が見つかりません。インストールしてから再実行してください。"
    exit 1
fi

# 既存クラスタが動いていたら削除確認
if k3d cluster list --no-headers | awk '{print $1}' | grep -qx "${CLUSTER_NAME}"; then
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

echo "[INFO] 擬似 3 層 k3d クラスタ '${CLUSTER_NAME}' を作成中..."
echo "  - server:0  : Control-Plane (taint: node-role.kubernetes.io/control-plane=true:NoSchedule)"
echo "  - agent:0   : System pool   (label: ctf.io/pool=system)"
echo "  - agent:1   : Challenge pool (label: ctf.io/pool=challenge, taint: ctf.io/pool=challenge:NoSchedule)"
echo "  - registry  : k3d-${REGISTRY_NAME}:0.0.0.0:${REGISTRY_PORT}"

k3d cluster create "${CLUSTER_NAME}" \
    --servers 1 \
    --agents 2 \
    --registry-create "k3d-${REGISTRY_NAME}:0.0.0.0:${REGISTRY_PORT}" \
    --port "8080:80@loadbalancer" \
    --port "8443:443@loadbalancer" \
    --port "30000-30009:30000-30009@agent:1" \
    --port "32000-32009:32000-32009@agent:1" \
    --k3s-node-label "ctf.io/pool=system@agent:0" \
    --k3s-node-label "ctf.io/pool=challenge@agent:1" \
    --k3s-arg "--node-taint=node-role.kubernetes.io/control-plane=true:NoSchedule@server:0" \
    --k3s-arg "--node-taint=ctf.io/pool=challenge:NoSchedule@agent:1"

echo ""
echo "[INFO] クラスタ作成完了！"
echo ""
echo "=== ノード・ラベル確認 ==="
kubectl get nodes -L ctf.io/pool
echo ""
echo "=== Taint 確認 ==="
kubectl get nodes -o custom-columns='NAME:.metadata.name,TAINTS:.spec.taints'
echo ""
echo "=== レジストリ確認 ==="
k3d registry list
echo ""
echo "=== kube-system Pod 確認 ==="
kubectl get pods -n kube-system -o wide
