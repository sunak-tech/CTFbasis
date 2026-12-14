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

	// 認証不要エンドポイント
	api.GET("/auth/config", h.AuthConfig)
	authGroup := api.Group("/auth", authRateLimit)
	authGroup.POST("/login", h.Login)
	authGroup.POST("/refresh", h.Refresh)
	authGroup.POST("/register", h.Register)
	authGroup.POST("/logout", h.Logout)
	authGroup.POST("/sso/ctfd", h.SSOCTFd)

	// JWT 保護エンドポイント
	protected := api.Group("", appmiddleware.JWT(cfg.JWTSecret, cfg.JWTAlgorithm))

	// challenges
	challenges := protected.Group("/challenges")
	requireAuthor := appmiddleware.RequireRoles("author", "admin")
	challenges.GET("", h.ListChallenges)
	challenges.POST("", h.CreateChallenge, requireAuthor)
	challenges.GET("/:id", h.GetChallenge)
	challenges.PATCH("/:id", h.UpdateChallenge, requireAuthor)
	challenges.DELETE("/:id", h.DeleteChallenge, requireAuthor)
	challenges.POST("/:id/publish", h.PublishChallenge, requireAuthor)
	challenges.POST("/:id/unpublish", h.UnpublishChallenge, requireAuthor)
	challenges.POST("/:id/artifact", h.UploadChallengeArtifact, requireAuthor)
	challenges.POST("/:id/instances", h.SpawnInstance, spawnRateLimit)

	// author
	protected.GET("/author/challenges", h.ListAuthorChallenges, requireAuthor)

	// instances
	// TODO: GetInstance / RestartInstance / DestroyInstance を実装する
	instances := protected.Group("/instances")
	instances.GET("/:id", h.GetInstance)
	instances.POST("/:id/restart", h.RestartInstance)
	instances.DELETE("/:id", h.DestroyInstance)

	// admin
	admin := protected.Group("/admin", appmiddleware.RequireRole("admin"))
	admin.GET("/instances", h.ListAdminInstances)
	admin.DELETE("/instances/:id", h.DeleteAdminInstance)
	admin.GET("/users", h.ListAdminUsers)
	admin.POST("/cleanup", h.CleanupAdminInstances)
	admin.GET("/stats", h.AdminStats)
	admin.PATCH("/users/:id/role", h.UpdateUserRoleAdmin)

	// 内部API（インスタンス固有 HMAC トークンで保護）
	internal := e.Group("/internal")
	internalInstances := internal.Group("/instances")
	internalInstances.POST("/:id/credentials", h.RegisterInstanceCredentials, appmiddleware.InstanceInternalToken(cfg.InternalAPIToken))

	return e, is
}
