package router

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/sunak-tech/CTFbasis/api/internal/auth"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/handler"
	appmiddleware "github.com/sunak-tech/CTFbasis/api/internal/middleware"
	k8sdriver "github.com/sunak-tech/CTFbasis/api/internal/runtime/k8s"
	"github.com/sunak-tech/CTFbasis/api/internal/service"
)

// New は Echo インスタンスを構築する。呼び出し元（main.go）が cleanup worker
// 等のバックグラウンド処理に同じ InstanceService を再利用できるよう、
// 構築済みの *service.InstanceService もあわせて返す。
func New(cfg *config.Config, d *db.DB) (*echo.Echo, *service.InstanceService) {
	// --- Runtime Driver 初期化 ---
	driver, err := k8sdriver.New(cfg)
	if err != nil {
		// k8s に繋がらない環境でも起動できるよう nil のまま続行
		slog.Warn("k8s runtime driver unavailable, SpawnInstance will return 503", "err", err)
		driver = nil
	}

	// --- instanceService 初期化 ---
	is := service.NewInstanceService(d, driver, cfg)
	// --- ChallengeService 初期化 ---
	// DeleteChallenge が instanceService.destroyInstance を再利用するため、
	// instanceService を先に構築して渡す。
	cs := service.NewChallengeService(d, driver, cfg, is)

	// --- Echo セットアップ ---
	e := echo.New()
	e.HideBanner = true
	e.HTTPErrorHandler = func(err error, c echo.Context) {
		e.DefaultHTTPErrorHandler(err, c)
	}

	e.Use(middleware.Recover())
	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     cfg.AllowedOrigins,
		AllowCredentials: true,
		AllowMethods: []string{
			http.MethodGet,
			http.MethodHead,
			http.MethodPut,
			http.MethodPatch,
			http.MethodPost,
			http.MethodDelete,
			http.MethodOptions,
		},
		AllowHeaders: []string{
			echo.HeaderOrigin,
			echo.HeaderContentType,
			echo.HeaderAccept,
			echo.HeaderAuthorization,
			echo.HeaderXRequestedWith,
		},
	}))

	// --- Redis クライアント初期化（レート制限 & CTFd SSO nonce ストアで共有） ---
	var (
		rlStore    appmiddleware.RateLimitStore
		nonceStore auth.NonceStore
	)
	if cfg.RedisURL != "" {
		redisClient, rErr := appmiddleware.NewRedisClient(cfg.RedisURL, cfg.RedisPassword)
		if rErr != nil {
			slog.Warn("redis client init failed, rate limiting disabled and CTFd SSO fail-closed", "err", rErr)
		} else if redisClient != nil {
			if cfg.RateLimitAuthPerMin > 0 || cfg.RateLimitSpawnPerMin > 0 {
				rlStore = appmiddleware.NewRedisRateLimitStore(redisClient)
			}
			nonceStore = auth.NewRedisNonceStore(redisClient)
		}
	}

	h := handler.New(d, cfg, cs, is, nonceStore)

	e.GET("/health", handler.Health)

	api := e.Group("/api")

	authRateLimit := appmiddleware.RateLimit(rlStore, "auth", cfg.RateLimitAuthPerMin, time.Minute, appmiddleware.KeyByClientIP)
	spawnRateLimit := appmiddleware.RateLimit(rlStore, "spawn", cfg.RateLimitSpawnPerMin, time.Minute, appmiddleware.KeyByUserIDOrIP)
	requireAdminHost := appmiddleware.RequireAdminHost(cfg.AdminHost)
	jwtAuth := appmiddleware.JWT(cfg.JWTSecret, cfg.JWTAlgorithm)
	requireAuthor := appmiddleware.RequireRoles("author", "admin")
	requireAdmin := appmiddleware.RequireRole("admin")

	// 認証不要エンドポイント
	api.GET("/auth/config", h.AuthConfig)
	// POST /api/auth/login は ADMIN_HOST 限定（非 ADMIN_HOST は 404 で存在を露出しない）
	api.POST("/auth/login", h.Login, requireAdminHost, authRateLimit)
	authGroup := api.Group("/auth", authRateLimit)
	authGroup.POST("/refresh", h.Refresh)
	authGroup.POST("/register", h.Register)
	authGroup.POST("/logout", h.Logout)
	authGroup.POST("/sso/ctfd", h.SSOCTFd)

	// challenges
	// 読み取り・起動は portal.* / admin.* 両方で許可。
	// 作問・公開・削除ルートは ADMIN_HOST 限定（requireAdminHost を JWT より先に評価する）。
	challenges := api.Group("/challenges")
	challenges.GET("", h.ListChallenges, jwtAuth)
	challenges.POST("", h.CreateChallenge, requireAdminHost, jwtAuth, requireAuthor)
	challenges.GET("/:id", h.GetChallenge, jwtAuth)
	challenges.PATCH("/:id", h.UpdateChallenge, requireAdminHost, jwtAuth, requireAuthor)
	challenges.DELETE("/:id", h.DeleteChallenge, requireAdminHost, jwtAuth, requireAuthor)
	challenges.POST("/:id/publish", h.PublishChallenge, requireAdminHost, jwtAuth, requireAuthor)
	challenges.POST("/:id/unpublish", h.UnpublishChallenge, requireAdminHost, jwtAuth, requireAuthor)
	challenges.POST("/:id/artifact", h.UploadChallengeArtifact, requireAdminHost, jwtAuth, requireAuthor)
	challenges.POST("/:id/instances", h.SpawnInstance, jwtAuth, spawnRateLimit)

	// author (ADMIN_HOST 限定)
	api.GET("/author/challenges", h.ListAuthorChallenges, requireAdminHost, jwtAuth, requireAuthor)

	// instances (portal.* / admin.* 両方で許可)
	instances := api.Group("/instances", jwtAuth)
	instances.GET("/:id", h.GetInstance)
	instances.POST("/:id/restart", h.RestartInstance)
	instances.DELETE("/:id", h.DestroyInstance)

	// admin (ADMIN_HOST 限定)
	admin := api.Group("/admin", requireAdminHost, jwtAuth, requireAdmin)
	admin.GET("/instances", h.ListAdminInstances)
	admin.DELETE("/instances/:id", h.DeleteAdminInstance)
	admin.GET("/users", h.ListAdminUsers)
	admin.POST("/users", h.CreateAdminUser)
	admin.POST("/cleanup", h.CleanupAdminInstances)
	admin.GET("/stats", h.AdminStats)
	admin.PATCH("/users/:id/role", h.UpdateUserRoleAdmin)

	// 内部API（インスタンス固有 HMAC トークンで保護）
	internal := e.Group("/internal")
	internalInstances := internal.Group("/instances")
	internalInstances.POST("/:id/credentials", h.RegisterInstanceCredentials, appmiddleware.InstanceInternalToken(cfg.InternalAPIToken))

	return e, is
}
