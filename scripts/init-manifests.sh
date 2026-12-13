#!/bin/bash
# k8s/apps の Kustomize overlay を一括 apply する
# 例: bash scripts/init-manifests.sh            (既定: dev-k3d)
#     OVERLAY=prod-proxmox bash scripts/init-manifests.sh
set -e

OVERLAY="${OVERLAY:-dev-k3d}"
TARGET_DIR="k8s/apps/overlays/${OVERLAY}"

if [ ! -d "${TARGET_DIR}" ]; then
    echo "[ERROR] overlay が見つかりません: ${TARGET_DIR}"
    exit 1
fi

echo "[INFO] Kustomize overlay '${OVERLAY}' を適用中..."
kubectl apply -k "${TARGET_DIR}"

echo "[INFO] 完了！"
kubectl get pods,svc,networkpolicy -n ctf-system -o wide
kubectl get pods,networkpolicy -n ctf-shared -o wide
