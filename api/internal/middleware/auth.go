package middleware

import (
	"github.com/golang-jwt/jwt/v5"
	echojwt "github.com/labstack/echo-jwt/v4"
	"github.com/labstack/echo/v4"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
)

const (
    CtxUserID = "user_id"
    CtxRole   = "role"
)

func JWT(secret, algorithm string) echo.MiddlewareFunc {
    if algorithm == "" {
        algorithm = jwt.SigningMethodHS256.Alg()
    }

    return echojwt.WithConfig(echojwt.Config{
        SigningKey:    []byte(secret),
        SigningMethod: algorithm,
        NewClaimsFunc: func(c echo.Context) jwt.Claims {
            return &auth.Claims{}
        },
        SuccessHandler: func(c echo.Context) {
            token, ok := c.Get("user").(*jwt.Token)
            if !ok {
                return
            }
            claims, ok := token.Claims.(*auth.Claims)
            if !ok {
                return
            }
            c.Set(CtxUserID, claims.UserID)
            c.Set(CtxRole, claims.Role)
        },
    })
}