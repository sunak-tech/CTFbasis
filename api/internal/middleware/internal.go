package middleware

import (
	"github.com/labstack/echo/v4"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
)

func InternalToken(token string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if !auth.ConstantTimeTokenEqual(token, c.Request().Header.Get("X-Internal-Token")) {
				return echo.ErrUnauthorized
			}
			return next(c)
		}
	}
}

// InstanceInternalToken は X-Internal-Token ヘッダが URL パラメータ :id に対して
// 派生されたインスタンス固有 HMAC トークンと一致するかを定数時間で検証する。
func InstanceInternalToken(masterSecret string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			instanceID := c.Param("id")
			token := c.Request().Header.Get("X-Internal-Token")
			if !auth.VerifyInstanceToken(masterSecret, instanceID, token) {
				return echo.ErrUnauthorized
			}
			return next(c)
		}
	}
}
