package handler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/labstack/echo/v4"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
)

// pgUniqueViolationCode は Postgres の unique_violation エラーコード。
// username の重複を 500 ではなく 409 として返すために使う。
const pgUniqueViolationCode = "23505"

type loginRequest struct {
	Username string `json:"username" validate:"required"`
	Password string `json:"password" validate:"required"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token" validate:"required"`
}

type registerRequest struct {
	Username string `json:"username" validate:"required"`
	Password string `json:"password" validate:"required"`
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

// Register godoc
// POST /api/auth/register
// username + password で role=player のユーザーを新規作成し、登録直後に
// トークンペアを返す（自動ログイン）。author への昇格は admin が
// PATCH /api/admin/users/:id/role で行う（UpdateUserRoleAdmin 参照）。
func (h *Handler) Register(c echo.Context) error {
	if !h.Cfg.AllowSelfRegister {
		return echo.NewHTTPError(http.StatusForbidden, "self registration is disabled")
	}

	var req registerRequest
	if err := c.Bind(&req); err != nil {
		return echo.ErrBadRequest
	}
	if req.Username == "" || req.Password == "" {
		return echo.ErrBadRequest
	}

	hashed, err := auth.HashPassword(req.Password)
	if err != nil {
		return echo.ErrInternalServerError
	}

	user, err := h.DB.Queries.CreateUser(c.Request().Context(), sqlc.CreateUserParams{
		Username:       req.Username,
		HashedPassword: hashed,
		Role:           "player",
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
			return echo.NewHTTPError(http.StatusConflict, "username already exists")
		}
		return echo.ErrInternalServerError
	}

	pair, err := auth.IssueTokenPair(user.ID.String(), user.Role, h.Cfg.JWTSecret, h.Cfg.JWTExpireMinutes)
	if err != nil {
		return echo.ErrInternalServerError
	}

	return c.JSON(http.StatusCreated, pair)
}

type ssoCTFdRequest struct {
	CTFdUserID int64  `json:"ctfd_user_id" validate:"required"`
	Username   string `json:"username" validate:"required"`
	Timestamp  int64  `json:"timestamp" validate:"required"`
	Signature  string `json:"signature" validate:"required"`
}

// SSOCTFd godoc
// POST /api/auth/sso/ctfd
// CTFd 側プラグイン（別リポジトリ、契約は docs/ctfd-sso-contract.md）が
// CTFD_SSO_SECRET で署名したリクエストを検証し、対応する CTFbasis ユーザー
// のトークンペアを返す。初回アクセス時は role=player でユーザーを自動作成する。
func (h *Handler) SSOCTFd(c echo.Context) error {
	if h.Cfg.CTFdSSOSecret == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "ctfd sso is not configured")
	}

	var req ssoCTFdRequest
	if err := c.Bind(&req); err != nil {
		return echo.ErrBadRequest
	}
	if req.CTFdUserID <= 0 || req.Username == "" || req.Timestamp <= 0 || req.Signature == "" {
		return echo.ErrBadRequest
	}

	skew := time.Since(time.Unix(req.Timestamp, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew > time.Duration(h.Cfg.CTFdSSOMaxSkewSeconds)*time.Second {
		return echo.NewHTTPError(http.StatusUnauthorized, "sso token expired")
	}

	payload := fmt.Sprintf("%d:%s:%d", req.CTFdUserID, req.Username, req.Timestamp)
	mac := hmac.New(sha256.New, []byte(h.Cfg.CTFdSSOSecret))
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(req.Signature)) {
		return echo.ErrUnauthorized
	}

	ctx := c.Request().Context()
	ctfdID := sql.NullInt64{Int64: req.CTFdUserID, Valid: true}

	user, err := h.DB.Queries.GetUserByCTFdID(ctx, ctfdID)
	if err != nil {
		// 未登録の CTFd ユーザーなら role=player で自動作成する。
		// パスワードはランダム生成し、通常の /api/auth/login では使えないようにする
		// (このユーザーは SSO 経由でのみログインできる)。
		randomPassword := make([]byte, 32)
		if _, rerr := rand.Read(randomPassword); rerr != nil {
			return echo.ErrInternalServerError
		}
		hashed, herr := auth.HashPassword(hex.EncodeToString(randomPassword))
		if herr != nil {
			return echo.ErrInternalServerError
		}

		user, err = h.DB.Queries.CreateUser(ctx, sqlc.CreateUserParams{
			Username:       req.Username,
			HashedPassword: hashed,
			Role:           "player",
			CtfdUserID:     ctfdID,
		})
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode {
				// username がローカルアカウントと衝突した場合のみ一度だけリトライする
				user, err = h.DB.Queries.CreateUser(ctx, sqlc.CreateUserParams{
					Username:       fmt.Sprintf("%s_ctfd%d", req.Username, req.CTFdUserID),
					HashedPassword: hashed,
					Role:           "player",
					CtfdUserID:     ctfdID,
				})
			}
			if err != nil {
				return echo.ErrInternalServerError
			}
		}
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
	if claims.TokenType != auth.TokenTypeRefresh {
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
