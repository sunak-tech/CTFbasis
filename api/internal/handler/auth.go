package handler

import "github.com/labstack/echo/v4"

func Login(c echo.Context) error {
	// TODO: POST /api/auth/login で JWT を発行する。
	return echo.ErrNotImplemented
}

func Refresh(c echo.Context) error {
	// TODO: POST /api/auth/refresh でリフレッシュトークンから再発行する。
	return echo.ErrNotImplemented
}
