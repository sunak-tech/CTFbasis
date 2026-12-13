package middleware

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// RequireRole は JWT ミドルウェアが context に設定した role が一致しなければ
// 403 を返す。JWT(...) より後段で使うこと。
func RequireRole(role string) echo.MiddlewareFunc {
	return RequireRoles(role)
}

// RequireRoles は JWT ミドルウェアが context に設定した role が指定された
// ロールのいずれにも一致しなければ 403 を返す。JWT(...) より後段で使うこと。
func RequireRoles(roles ...string) echo.MiddlewareFunc {
	allowed := make(map[string]struct{}, len(roles))
	for _, r := range roles {
		allowed[r] = struct{}{}
	}
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			actual, _ := c.Get(CtxRole).(string)
			if _, ok := allowed[actual]; !ok {
				return echo.NewHTTPError(http.StatusForbidden, "forbidden")
			}
			return next(c)
		}
	}
}
