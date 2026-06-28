# デプロイ手順

## 必要環境

- Ubuntu 22.04 / Debian 12 推奨
- CPU: 2 core 以上
- RAM: 4GB 以上（専用インスタンスを多く使う場合は 8GB 以上推奨）
- ドメイン + ワイルドカード DNS（`*.challs.example.com` → サーバーIP）

## ローカル開発

```bash
# k3d インストール
curl -s https://raw.githubusercontent.com/k3d-io/k3d/main/install.sh | bash

# 開発クラスタ起動
bash scripts/dev-cluster.sh

# マニフェスト適用
bash scripts/init-manifests.sh
```

## 本番デプロイ

```bash
# 1. リポジトリをクローン
git clone https://github.com/sunak-tech/CTFbasis.git
cd CTFbasis

# 2. 環境変数設定
cp .env.example .env
vim .env   # 各値を本番用に変更

# 3. k3s インストール・初期設定
bash scripts/setup-k3s.sh

# 4. アプリデプロイ
bash scripts/init-manifests.sh
```
