package handler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/labstack/echo/v4"
	sqlc "github.com/sunak-tech/CTFbasis/api/db/sqlc"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	appmiddleware "github.com/sunak-tech/CTFbasis/api/internal/middleware"
)

// pgUniqueViolationCode は Postgres の unique_violation エラーコード。
// username の重複を 500 ではなく 409 として返すために使う。
const pgUniqueViolationCode = "23505"

const (
	RefreshTokenCookieName   = "ctfbasis_refresh_token"
	refreshTokenCookiePath   = "/api/auth"
	refreshTokenCookieMaxAge = 7 * 24 * 3600
	minSSONonceLength        = 16
)

type loginRequest struct {
	Username string `json:"username" validate:"required"`
	Password string `json:"password" validate:"required"`
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

type registerRequest struct {
	Username string `json:"username" validate:"required"`
	Password string `json:"password" validate:"required"`
}

type accessTokenResponse struct {
	AccessToken string `json:"access_token"`
}

type authConfigResponse struct {
	AllowSelfRegister  bool `json:"allow_self_register"`
	AllowPasswordLogin bool `json:"allow_password_login"`
	IsAdminHost        bool `json:"is_admin_host"`
}

func (h *Handler) setRefreshTokenCookie(c echo.Context, token string) {
	c.SetCookie(&http.Cookie{
		Name:     RefreshTokenCookieName,
		Value:    token,
		Path:     refreshTokenCookiePath,
		MaxAge:   refreshTokenCookieMaxAge,
		HttpOnly: true,
		Secure:   h.Cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *Handler) clearRefreshTokenCookie(c echo.Context) {
	c.SetCookie(&http.Cookie{
		Name:     RefreshTokenCookieName,
		Value:    "",
		Path:     refreshTokenCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.Cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

// AuthConfig godoc
// GET /api/auth/config
// ログイン・登録画面が参照する公開認証設定を返す（認証不要）。
func (h *Handler) AuthConfig(c echo.Context) error {
	adminHost := appmiddleware.NormalizeHost(h.Cfg.AdminHost)
	isAdminHost := appmiddleware.IsAdminHostRequest(c, adminHost)
	allowPasswordLogin := isAdminHost
	allowSelfRegister := h.Cfg.AllowSelfRegister && (adminHost == "" || !isAdminHost)

	return c.JSON(http.StatusOK, authConfigResponse{
		AllowSelfRegister:  allowSelfRegister,
		AllowPasswordLogin: allowPasswordLogin,
		IsAdminHost:        isAdminHost,
	})
}

// Login godoc
// POST /api/auth/login
// username + password を受け取り、リフレッシュトークンを HttpOnly Cookie に設定して
// アクセストークンのみを JSON で返す。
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

	if appmiddleware.NormalizeHost(h.Cfg.AdminHost) != "" && user.Role == "player" {
		return echo.NewHTTPError(http.StatusForbidden, "player login is not allowed on admin host")
	}

	pair, err := auth.IssueTokenPair(user.ID.String(), user.Role, h.Cfg.JWTSecret, h.Cfg.JWTExpireMinutes)
	if err != nil {
		return echo.ErrInternalServerError
	}

	h.setRefreshTokenCookie(c, pair.RefreshToken)
	return c.JSON(http.StatusOK, accessTokenResponse{AccessToken: pair.AccessToken})
}

// Register godoc
// POST /api/auth/register
// username + password で role=player のユーザーを新規作成し、登録直後に
// HttpOnly Cookie でリフレッシュトークンを設定しアクセストークンを返す（自動ログイン）。
// author への昇格は admin が PATCH /api/admin/users/:id/role で行う（UpdateUserRoleAdmin 参照）。
func (h *Handler) Register(c echo.Context) error {
	adminHost := appmiddleware.NormalizeHost(h.Cfg.AdminHost)
	if !h.Cfg.AllowSelfRegister || (adminHost != "" && appmiddleware.IsAdminHostRequest(c, adminHost)) {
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

	h.setRefreshTokenCookie(c, pair.RefreshToken)
	return c.JSON(http.StatusCreated, accessTokenResponse{AccessToken: pair.AccessToken})
}

// Logout godoc
// POST /api/auth/logout
// リフレッシュトークン Cookie を破棄して 204 No Content を返す。
func (h *Handler) Logout(c echo.Context) error {
	h.clearRefreshTokenCookie(c)
	return c.NoContent(http.StatusNoContent)
}

type ssoCTFdRequest struct {
	CTFdUserID int64  `json:"ctfd_user_id" validate:"required"`
	Username   string `json:"username" validate:"required"`
	Timestamp  int64  `json:"timestamp" validate:"required"`
	Nonce      string `json:"nonce" validate:"required"`
	Signature  string `json:"signature" validate:"required"`
}

// SSOCTFd godoc
// POST /api/auth/sso/ctfd
// CTFd 側プラグイン（別リポジトリ、契約は docs/ctfd-sso-contract.md）が
// CTFD_SSO_SECRET で署名したリクエストを検証し、nonce を原子的に消費した上で
// 対応する CTFbasis ユーザーのリフレッシュ Cookie を設定しアクセストークンを返す。
// 初回アクセス時は role=player でユーザーを自動作成する。
func (h *Handler) SSOCTFd(c echo.Context) error {
	if appmiddleware.NormalizeHost(h.Cfg.AdminHost) != "" && appmiddleware.IsAdminHostRequest(c, h.Cfg.AdminHost) {
		return echo.ErrNotFound
	}
	if h.Cfg.CTFdSSOSecret == "" {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "ctfd sso is not configured")
	}

	var req ssoCTFdRequest
	if err := c.Bind(&req); err != nil {
		return echo.ErrBadRequest
	}
	if req.CTFdUserID <= 0 || req.Username == "" || req.Timestamp <= 0 || len(strings.TrimSpace(req.Nonce)) < minSSONonceLength || req.Signature == "" {
		return echo.ErrBadRequest
	}

	skew := time.Since(time.Unix(req.Timestamp, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew > time.Duration(h.Cfg.CTFdSSOMaxSkewSeconds)*time.Second {
		return echo.NewHTTPError(http.StatusUnauthorized, "sso token expired")
	}

	payload := fmt.Sprintf("%d:%s:%d:%s", req.CTFdUserID, req.Username, req.Timestamp, req.Nonce)
	mac := hmac.New(sha256.New, []byte(h.Cfg.CTFdSSOSecret))
	mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(req.Signature)) {
		return echo.ErrUnauthorized
	}

	// リプレイ防止: NonceStore 未設定またはストア障害時は Fail-Closed (503) で拒否する。
	if h.NonceStore == nil {
		slog.Error("SSOCTFd: nonce store is not configured (fail-closed)")
		return echo.NewHTTPError(http.StatusServiceUnavailable, "sso replay protection unavailable")
	}
	nonceTTL := time.Duration(h.Cfg.CTFdSSOMaxSkewSeconds*2+60) * time.Second
	consumed, err := h.NonceStore.Consume(c.Request().Context(), req.Nonce, nonceTTL)
	if err != nil {
		slog.Error("SSOCTFd: nonce store error (fail-closed)", "err", err)
		return echo.NewHTTPError(http.StatusServiceUnavailable, "sso replay protection unavailable")
	}
	if !consumed {
		return echo.NewHTTPError(http.StatusUnauthorized, "sso nonce already used")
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

	if user.Role == "admin" || user.Role == "author" {
		return echo.NewHTTPError(http.StatusForbidden, "privileged accounts cannot sign in via CTFd SSO")
	}

	pair, err := auth.IssueTokenPair(user.ID.String(), user.Role, h.Cfg.JWTSecret, h.Cfg.JWTExpireMinutes)
	if err != nil {
		return echo.ErrInternalServerError
	}

	h.setRefreshTokenCookie(c, pair.RefreshToken)
	return c.JSON(http.StatusOK, accessTokenResponse{AccessToken: pair.AccessToken})
}

// Refresh godoc
// POST /api/auth/refresh
// HttpOnly Cookie (ctfbasis_refresh_token) を優先し、不在・空の場合のみ
// JSON ボディの refresh_token にフォールバックして検証・ローテーションする。
func (h *Handler) Refresh(c echo.Context) error {
	var refreshToken string
	if cookie, err := c.Cookie(RefreshTokenCookieName); err == nil {
		refreshToken = strings.TrimSpace(cookie.Value)
	}
	if refreshToken == "" {
		var req refreshRequest
		if err := c.Bind(&req); err != nil {
			return echo.ErrBadRequest
		}
		refreshToken = strings.TrimSpace(req.RefreshToken)
	}
	if refreshToken == "" {
		return echo.ErrUnauthorized
	}

	claims, err := auth.ParseClaims(refreshToken, h.Cfg.JWTSecret)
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

	// ホスト分離が有効な場合、昇格・降格後のロールとホストの整合性を左右対称に検証する
	if adminHost := appmiddleware.NormalizeHost(h.Cfg.AdminHost); adminHost != "" {
		isAdminHost := appmiddleware.IsAdminHostRequest(c, adminHost)
		if !isAdminHost && (user.Role == "admin" || user.Role == "author") {
			h.clearRefreshTokenCookie(c)
			return echo.NewHTTPError(http.StatusForbidden, "privileged accounts must use admin host")
		}
		if isAdminHost && user.Role == "player" {
			h.clearRefreshTokenCookie(c)
			return echo.NewHTTPError(http.StatusForbidden, "player accounts are not allowed on admin host")
		}
	}

	pair, err := auth.IssueTokenPair(user.ID.String(), user.Role, h.Cfg.JWTSecret, h.Cfg.JWTExpireMinutes)
	if err != nil {
		return echo.ErrInternalServerError
	}

	h.setRefreshTokenCookie(c, pair.RefreshToken)
	return c.JSON(http.StatusOK, accessTokenResponse{AccessToken: pair.AccessToken})
}
