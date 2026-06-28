package middleware

import "github.com/labstack/echo/v4"

func InternalToken(token string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if c.Request().Header.Get("X-Internal-Token") != token {
				return echo.ErrUnauthorized
			}
			return next(c)
		}
	}
}