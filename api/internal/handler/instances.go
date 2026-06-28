package handler

import "github.com/labstack/echo/v4"

func SpawnInstance(c echo.Context) error {
	// TODO: POST /api/challenges/:id/instances で専用インスタンス起動（player）を行う。
	return echo.ErrNotImplemented
}

func GetInstance(c echo.Context) error {
	// TODO: GET /api/instances/:id で状態・接続情報を返す。
	return echo.ErrNotImplemented
}

func RestartInstance(c echo.Context) error {
	// TODO: POST /api/instances/:id/restart でインスタンス再起動を行う。
	return echo.ErrNotImplemented
}

func DestroyInstance(c echo.Context) error {
	// TODO: DELETE /api/instances/:id でインスタンス破棄を行う。
	return echo.ErrNotImplemented
}

func RegisterInstanceCredentials(c echo.Context) error {
	// TODO: POST /internal/instances/:id/credentials で SSH 認証情報登録（コンテナ内部）を行う。
	return echo.ErrNotImplemented
}
