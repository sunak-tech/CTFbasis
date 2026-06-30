package handler

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// TODO: ListAdminInstances を実装する (GET /api/admin/instances)
// 全インスタンス一覧を返す（admin ロールのみ）
func (h *Handler) ListAdminInstances(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}

// TODO: ListAdminUsers を実装する (GET /api/admin/users)
// 全ユーザー一覧を返す（admin ロールのみ）
func (h *Handler) ListAdminUsers(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}

// TODO: CleanupAdminInstances を実装する (POST /api/admin/cleanup)
// TTL 切れインスタンスを一括削除する（admin ロールのみ）
func (h *Handler) CleanupAdminInstances(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}

// TODO: AdminStats を実装する (GET /api/admin/stats)
// インスタンス数・チャレンジ数などの統計を返す（admin ロールのみ）
func (h *Handler) AdminStats(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}

// TODO: RegisterInstanceCredentials を実装する (POST /internal/instances/:id/credentials)
// SSH チャレンジ用の認証情報を DB に登録する（内部API）
func (h *Handler) RegisterInstanceCredentials(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}
