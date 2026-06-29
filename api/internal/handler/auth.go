package handler

import (
	"net/http"

	"github.com/google/uuid"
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

// Login godoc
// POST /api/auth/login
// username + password を受け取り、JWT ペア（access + refresh）を返す。
func (h *Handler) Login(c echo.Context) error {
	var req loginRequest
	if err := c.Bind(&req); err != nil {
		return echo.ErrBadRequest
	}

	user, err := h.DB.Queries.GetUserByUsername(c.Request().Context(), req.Username)
	if err != nil {
		// ユーザーが存在しない場合も Unauthorized で統一（ユーザー名の存在を外部に漏らさない）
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

// Refresh godoc
// POST /api/auth/refresh
// リフレッシュトークンを検証し、新しい JWT ペアを返す。
func (h *Handler) Refresh(c echo.Context) error {
	var req refreshRequest
	if err := c.Bind(&req); err != nil {
		return echo.ErrBadRequest
	}

	claims, err := auth.ParseClaims(req.RefreshToken, h.Cfg.JWTSecret)
	if err != nil {
		return echo.ErrUnauthorized
	}

	// claims.UserID は string のため uuid.UUID に変換してから DB に渡す
	uid, err := uuid.Parse(claims.UserID)
	if err != nil {
		return echo.ErrUnauthorized
	}

	// リフレッシュトークンは role を持たないため、最新の role を DB から取得する
	user, err := h.DB.Queries.GetUserByID(c.Request().Context(), uid)
	if err != nil {
		return echo.ErrUnauthorized
	}

	pair, err := auth.IssueTokenPair(user.ID.String(), user.Role, h.Cfg.JWTSecret, h.Cfg.JWTExpireMinutes)
	if err != nil {
		return echo.ErrInternalServerError
	}

	return c.JSON(http.StatusOK, pair)
}
