package handler

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// TODO: SpawnInstance を実装する (POST /api/challenges/:id/instances)
// チャレンジタイプに応じて RuntimeDriver.Spawn() を呼び、Instance レコードを DB に保存する
func (h *Handler) SpawnInstance(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}

// TODO: GetInstance を実装する (GET /api/instances/:id)
// DB から Instance を取得して ConnectionInfo を返す
func (h *Handler) GetInstance(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}

// TODO: RestartInstance を実装する (POST /api/instances/:id/restart)
// RuntimeDriver.Restart() を呼ぶ
func (h *Handler) RestartInstance(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}

// TODO: DestroyInstance を実装する (DELETE /api/instances/:id)
// RuntimeDriver.Destroy() を呼び、DB の Instance レコードを削除する
func (h *Handler) DestroyInstance(c echo.Context) error {
	return echo.NewHTTPError(http.StatusNotImplemented, "not implemented")
}
