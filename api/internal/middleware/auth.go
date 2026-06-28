package middleware

import (
	"github.com/golang-jwt/jwt/v5"
	echojwt "github.com/labstack/echo-jwt/v4"
	"github.com/labstack/echo/v4"
)

func JWT(secret, algorithm string) echo.MiddlewareFunc {
	if algorithm == "" {
		algorithm = jwt.SigningMethodHS256.Alg()
	}

	return echojwt.WithConfig(echojwt.Config{
		SigningKey:    []byte(secret),
		SigningMethod: algorithm,
	})
}
