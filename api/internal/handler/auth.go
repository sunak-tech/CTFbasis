package handler

import (
    "net/http"

    "github.com/labstack/echo/v4"
    "github.com/sunak-tech/CTFbasis/api/internal/auth"
)

type loginRequest struct {
    Username string `json:"username" validate:"required"`
    Password string `json:"password" validate:"required"`
}

type refreshRequest struct {
    RefreshToken string `json:"refresh_token" validate:"required"`
}

func (h *Handler) Login(c echo.Context) error {
    var req loginRequest
    if err := c.Bind(&req); err != nil {
        return echo.ErrBadRequest
    }

    user, err := h.DB.Queries.GetUserByUsername(c.Request().Context(), req.Username)
    if err != nil {
        // ユーザーが存在しない場合も Unauthorized で統一
        return echo.ErrUnauthorized
    }

    if !auth.CheckPassword(req.Password, user.HashedPassword) {
        return echo.ErrUnauthorized
    }

    pair, err := auth.IssueTokenPair(user.ID.String(), user.Role, h.Cfg.JWTSecret, h.Cfg.JWTExpireMinutes)
    if err != nil {
        return echo.ErrInternalServerError
    }

    return c.JSON(http.StatusOK, pair)
}

func (h *Handler) Refresh(c echo.Context) error {
    var req refreshRequest
    if err := c.Bind(&req); err != nil {
        return echo.ErrBadRequest
    }

    claims, err := auth.ParseClaims(req.RefreshToken, h.Cfg.JWTSecret)
    if err != nil {
        return echo.ErrUnauthorized
    }

    // リフレッシュトークンは role を持たないため DB から最新 role を取得
    user, err := h.DB.Queries.GetUserByID(c.Request().Context(), claims.UserID)
    if err != nil {
        return echo.ErrUnauthorized
    }

    pair, err := auth.IssueTokenPair(user.ID.String(), user.Role, h.Cfg.JWTSecret, h.Cfg.JWTExpireMinutes)
    if err != nil {
        return echo.ErrInternalServerError
    }

    return c.JSON(http.StatusOK, pair)
}