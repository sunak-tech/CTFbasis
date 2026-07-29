package middleware

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// RequireRole は JWT ミドルウェアが context に設定した role が一致しなければ
// 403 を返す。JWT(...) より後段で使うこと。
func RequireRole(role string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			actual, _ := c.Get(CtxRole).(string)
			if actual != role {
				return echo.NewHTTPError(http.StatusForbidden, "forbidden")
			}
			return next(c)
		}
	}
}
