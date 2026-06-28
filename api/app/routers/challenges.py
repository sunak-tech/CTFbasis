from fastapi import APIRouter

router = APIRouter()

# TODO: チャレンジ管理エンドポイント
# GET    /api/challenges              - 一覧取得（player）
# POST   /api/challenges              - チャレンジ登録（author）
# GET    /api/challenges/{id}         - 詳細取得
# PATCH  /api/challenges/{id}         - 更新（author）
# DELETE /api/challenges/{id}         - 削除（admin）
# POST   /api/challenges/{id}/publish - 公開（author）
# POST   /api/challenges/{id}/artifact - イメージ・Compose アップロード
