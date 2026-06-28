#!/bin/bash
# 本番サーバーに k3s をインストールして初期設定する
set -e

echo "[INFO] k3s をインストール中..."
curl -sfL https://get.k3s.io | sh -

echo "[INFO] k3s の起動を待機中..."
until kubectl get nodes &> /dev/null; do
    sleep 2
done

echo "[INFO] プライベートレジストリの設定..."
mkdir -p /etc/rancher/k3s
cat > /etc/rancher/k3s/registries.yaml <<EOF
mirrors:
  registry.ctf-system.svc.cluster.local:5000:
    endpoint:
      - "http://registry.ctf-system.svc.cluster.local:5000"
EOF

echo "[INFO] Traefik カスタマイズ設定を配置..."
cp k8s/traefik/traefik-custom.yaml /var/lib/rancher/k3s/server/manifests/traefik-custom.yaml

echo "[INFO] k3s を再起動..."
systemctl restart k3s

echo "[INFO] セットアップ完了！"
echo ""
echo "次のステップ:"
echo "  bash scripts/init-manifests.sh   # アプリをデプロイ"
