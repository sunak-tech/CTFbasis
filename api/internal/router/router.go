package router

import (
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/sunak-tech/CTFbasis/api/internal/config"
	"github.com/sunak-tech/CTFbasis/api/internal/db"
	"github.com/sunak-tech/CTFbasis/api/internal/handler"
	appmiddleware "github.com/sunak-tech/CTFbasis/api/internal/middleware"
)

func New(cfg *config.Config, d *db.DB) *echo.Echo {
	e := echo.New()
	e.HideBanner = true
	e.HTTPErrorHandler = func(err error, c echo.Context) {
		e.DefaultHTTPErrorHandler(err, c)
	}
	 h := handler.New(d, cfg)  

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
		AllowHeaders: []string{"*"},
	}))

	e.GET("/health", handler.Health)

	api := e.Group("/api")
	auth := api.Group("/auth")
	auth.POST("/login", handler.Login)
	auth.POST("/refresh", handler.Refresh)
	authGroup.POST("/login", h.Login)
    authGroup.POST("/refresh", h.Refresh)
	protected := api.Group("", appmiddleware.JWT(cfg.JWTSecret, cfg.JWTAlgorithm))

	challenges := protected.Group("/challenges")
	challenges.GET("", handler.ListChallenges)
	challenges.POST("", handler.CreateChallenge)
	challenges.GET("/:id", handler.GetChallenge)
	challenges.PATCH("/:id", handler.UpdateChallenge)
	challenges.DELETE("/:id", handler.DeleteChallenge)
	challenges.POST("/:id/publish", handler.PublishChallenge)
	challenges.POST("/:id/artifact", handler.UploadChallengeArtifact)
	challenges.POST("/:id/instances", handler.SpawnInstance)

	instances := protected.Group("/instances")
	instances.GET("/:id", handler.GetInstance)
	instances.POST("/:id/restart", handler.RestartInstance)
	instances.DELETE("/:id", handler.DestroyInstance)

	admin := protected.Group("/admin")
	admin.GET("/instances", handler.ListAdminInstances)
	admin.GET("/users", handler.ListAdminUsers)
	admin.POST("/cleanup", handler.CleanupAdminInstances)
	admin.GET("/stats", handler.AdminStats)

	
	internal := e.Group("/internal", appmiddleware.InternalToken(cfg.InternalAPIToken))
	internalInstances := internal.Group("/instances")
	internalInstances.POST("/:id/credentials", handler.RegisterInstanceCredentials)

	return e
}
