package handler

import "github.com/labstack/echo/v4"

func ListAdminInstances(c echo.Context) error {
	// TODO: GET /api/admin/instances で全インスタンス一覧を返す。
	return echo.ErrNotImplemented
}

func ListAdminUsers(c echo.Context) error {
	// TODO: GET /api/admin/users でユーザー一覧を返す。
	return echo.ErrNotImplemented
}

func CleanupAdminInstances(c echo.Context) error {
	// TODO: POST /api/admin/cleanup で期限切れインスタンスを強制 cleanup する。
	return echo.ErrNotImplemented
}

func AdminStats(c echo.Context) error {
	// TODO: GET /api/admin/stats でリソース使用状況を返す。
	return echo.ErrNotImplemented
}
