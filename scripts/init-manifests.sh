#!/bin/bash
# k8s/system, k8s/shared のマニフェストを一括 apply する
set -e

echo "[INFO] Namespace を作成中..."
kubectl apply -f k8s/system/namespace.yaml
kubectl apply -f k8s/shared/namespace.yaml

echo "[INFO] ctf-system をデプロイ中..."
kubectl apply -f k8s/system/

echo "[INFO] ctf-shared をデプロイ中..."
kubectl apply -f k8s/shared/

echo "[INFO] 完了！"
kubectl get pods -n ctf-system
kubectl get pods -n ctf-shared
