from fastapi import APIRouter

router = APIRouter()

# TODO: インスタンス管理エンドポイント
# POST   /api/challenges/{id}/instances  - 専用インスタンス起動（player）
# GET    /api/instances/{id}             - 状態・接続情報取得
# POST   /api/instances/{id}/restart     - 再起動
# DELETE /api/instances/{id}             - 破棄
# POST   /internal/instances/{id}/credentials - SSH 認証情報登録（コンテナ内部から）
