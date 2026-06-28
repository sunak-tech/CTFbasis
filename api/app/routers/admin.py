from fastapi import APIRouter

router = APIRouter()

# TODO: 管理者エンドポイント
# GET  /api/admin/instances      - 全インスタンス一覧
# GET  /api/admin/users          - ユーザー一覧
# POST /api/admin/cleanup        - 期限切れインスタンスの強制 cleanup
# GET  /api/admin/stats          - リソース使用状況
