package server

import (
	"net/http"

	"chuongpl/calo-tracking/internal/feature/auth"
	"chuongpl/calo-tracking/internal/features/telegram"

	"github.com/labstack/echo/v5"
)

func (s *Server) SetupRoutes() {
	s.echo.GET("/health", s.healthCheck)

	v1 := s.echo.Group("/api/v1")

	authGroup := v1.Group("/auth")
	authGroup.POST("/register", s.authHandler.Register)
	authGroup.POST("/login", s.authHandler.Login)
	authGroup.POST("/refresh", s.authHandler.RefreshToken)
	authGroup.POST("/logout", s.authHandler.Logout, auth.JWTAuth(s.cfg, s.log, s.blacklistChecker))
	authGroup.POST("/activate", s.activationHdl.Activate, auth.JWTAuth(s.cfg, s.log, s.blacklistChecker))

	jwt := auth.JWTAuth(s.cfg, s.log, s.blacklistChecker)
	requireActive := auth.RequireActive(s.userService, s.log)
	requireAdmin := auth.RequireAdmin(s.userService, s.log)

	userGroup := v1.Group("/users", jwt, requireActive)
	userGroup.GET("", s.userHandler.GetAllUsers)
	userGroup.GET("/:id", s.userHandler.GetUserByID)
	userGroup.PUT("/:id", s.userHandler.UpdateUser)
	userGroup.DELETE("/:id", s.userHandler.DeleteUser)

	profileGroup := v1.Group("/profiles", jwt, requireActive)
	profileGroup.GET("/me", s.profileHandler.GetMe)
	profileGroup.PUT("/me", s.profileHandler.UpdateMe)

	bodyGroup := v1.Group("/body", jwt, requireActive)
	bodyGroup.POST("/measurements", s.bodyHandler.LogMeasurement)
	bodyGroup.GET("/measurements", s.bodyHandler.ListMeasurements)
	bodyGroup.GET("/latest", s.bodyHandler.GetLatest)
	bodyGroup.GET("/trend", s.bodyHandler.GetTrend)

	nutritionGroup := v1.Group("/nutrition", jwt, requireActive)
	nutritionGroup.GET("/foods", s.nutritionHandler.SearchFoods)
	nutritionGroup.POST("/foods", s.nutritionHandler.CreateFood)
	nutritionGroup.PUT("/foods/:id", s.nutritionHandler.UpdateFood)
	nutritionGroup.DELETE("/foods/:id", s.nutritionHandler.DeleteFood)
	nutritionGroup.POST("/meals", s.nutritionHandler.LogMeal)
	nutritionGroup.GET("/meals", s.nutritionHandler.ListMeals)
	nutritionGroup.DELETE("/meals/:id", s.nutritionHandler.DeleteMeal)
	nutritionGroup.POST("/water", s.nutritionHandler.LogWater)
	nutritionGroup.GET("/water", s.nutritionHandler.ListWater)
	nutritionGroup.GET("/targets", s.nutritionHandler.GetTargets)
	nutritionGroup.PUT("/targets", s.nutritionHandler.UpsertTarget)
	nutritionGroup.GET("/summary", s.nutritionHandler.GetSummary)

	tgGroup := v1.Group("/telegram", jwt, requireActive)
	tgGroup.POST("/link-code", s.tgHandler.CreateLinkCode)
	tgGroup.GET("/account", s.tgHandler.GetAccount)
	tgGroup.DELETE("/account", s.tgHandler.Unlink)

	adminGroup := v1.Group("/admin", jwt, requireActive, requireAdmin)
	adminGroup.POST("/activation-keys", s.activationHdl.GenerateKeys)
	adminGroup.GET("/activation-keys", s.activationHdl.ListKeys)

	// Public: called by Telegram servers, not by users. Authenticity comes
	// from the middleware chain (secret token, then external identity),
	// not JWT (see Handler.Webhook).
	v1.POST("/telegram/webhook", s.tgHandler.Webhook,
		telegram.VerifyWebhookSecret(s.cfg.TelegramWebhookSecret),
		telegram.RequireIdentity(s.identityRepo, s.userService, s.log),
	)
}

func (s *Server) healthCheck(c *echo.Context) error {
	ctx := c.Request().Context()

	sqlDB, err := s.gormDB.DB()
	if err != nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{
			"status":   "unhealthy",
			"database": err.Error(),
		})
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{
			"status":   "unhealthy",
			"database": err.Error(),
		})
	}

	return c.JSON(http.StatusOK, map[string]string{"status": "healthy"})
}
