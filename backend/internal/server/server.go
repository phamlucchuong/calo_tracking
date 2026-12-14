package server

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"chuongpl/calo-tracking/internal/config"
	"chuongpl/calo-tracking/internal/feature/activation"
	"chuongpl/calo-tracking/internal/feature/auth"
	"chuongpl/calo-tracking/internal/feature/identity"
	"chuongpl/calo-tracking/internal/feature/user"
	"chuongpl/calo-tracking/internal/features/body"
	"chuongpl/calo-tracking/internal/features/nutrition"
	"chuongpl/calo-tracking/internal/features/profile"
	"chuongpl/calo-tracking/internal/features/telegram"
	"chuongpl/calo-tracking/internal/platform/cache"

	"github.com/labstack/echo/v5"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type Server struct {
	echo             *echo.Echo
	cfg              *config.Config
	log              *slog.Logger
	gormDB           *gorm.DB
	rdb              *redis.Client
	blacklistChecker auth.BlacklistChecker
	userHandler      *user.Handler
	userService      user.Service
	authHandler      *auth.Handler
	authService      auth.Service
	activationSvc    activation.Service
	activationHdl    *activation.Handler
	profileHandler   *profile.Handler
	profileService   profile.Service
	bodyHandler      *body.Handler
	bodyService      body.Service
	nutritionHandler *nutrition.Handler
	nutritionService nutrition.Service
	tgHandler        *telegram.Handler
	tgService        telegram.Service
	tgClient         telegram.BotClient
	identityRepo     identity.Repository
}

func NewServer(cfg *config.Config, log *slog.Logger, gormDB *gorm.DB, rdb *redis.Client) *Server {
	e := echo.New()
	s := &Server{
		echo:   e,
		cfg:    cfg,
		log:    log,
		gormDB: gormDB,
		rdb:    rdb,
	}

	redisCache := cache.NewRedisCache(rdb)
	s.blacklistChecker = auth.NewBlacklistChecker(redisCache)

	userRepo := user.NewRepository(gormDB)
	s.userService = user.NewService(userRepo, cfg, log)
	s.userHandler = user.NewHandler(s.userService, cfg, log)

	s.authService = auth.NewService(s.userService, redisCache, cfg, log)
	s.authHandler = auth.NewHandler(s.authService, cfg, log)

	activationRepo := activation.NewRepository(gormDB)
	s.activationSvc = activation.NewService(gormDB, activationRepo, userRepo)
	s.activationHdl = activation.NewHandler(s.activationSvc, cfg, log)

	profileRepo := profile.NewRepository(gormDB)
	s.profileService = profile.NewService(profileRepo, log)
	s.profileHandler = profile.NewHandler(s.profileService, cfg, log)

	bodyRepo := body.NewRepository(gormDB)
	s.bodyService = body.NewService(bodyRepo, s.profileService, log)
	s.bodyHandler = body.NewHandler(s.bodyService, cfg, log)

	nutritionRepo := nutrition.NewRepository(gormDB)
	s.nutritionService = nutrition.NewService(nutritionRepo, s.profileService, s.bodyService, log)
	s.nutritionHandler = nutrition.NewHandler(s.nutritionService, cfg, log)

	tgRepo := telegram.NewRepository(gormDB)
	s.tgClient = telegram.NewHTTPBotClient(cfg.TelegramAPIBase, cfg.TelegramBotToken)
	s.identityRepo = identity.NewRepository(gormDB)
	var tgAssistant telegram.Assistant
	if cfg.OpencodeAPIKey != "" {
		tgAssistant = telegram.NewOpencodeAssistant(cfg.OpencodeAPIBaseURL, cfg.OpencodeAPIKey, cfg.OpencodeModel)
	} else {
		log.Warn("OPENCODE_API_KEY is empty — bot hỏi-đáp AI tắt, text lạ giữ behavior cũ")
	}
	s.tgService = telegram.NewService(tgRepo, redisCache, s.authService, s.userService, s.activationSvc, s.bodyService, s.nutritionService, s.profileService, cfg.Environment, tgAssistant, s.identityRepo, log)
	s.tgHandler = telegram.NewHandler(s.tgService, s.tgClient, cfg, log)

	s.echo.Validator = NewValidator()
	s.setupMiddleware()
	s.SetupRoutes()

	return s
}

func (s *Server) Start(ctx context.Context) error {
	s.log.Info("server starting", slog.String("port", s.cfg.Port))

	sc := echo.StartConfig{
		Address:         ":" + s.cfg.Port,
		GracefulTimeout: 10 * time.Second,
		HideBanner:      true,
	}

	return sc.Start(ctx, s.echo)
}

// SetupTelegramWebhook registers the public webhook URL with Telegram so
// bot updates arrive as POSTs to /api/v1/telegram/webhook instead of
// long-polling. It is a no-op when the bot is disabled or no webhook URL
// is configured (e.g. local dev without a public tunnel).
func (s *Server) SetupTelegramWebhook(ctx context.Context) error {
	if !s.cfg.TelegramEnabled || s.cfg.TelegramBotToken == "" {
		s.log.Info("telegram bot disabled (set TELEGRAM_ENABLED=true and TELEGRAM_BOT_TOKEN to enable)")
		return nil
	}
	if s.cfg.TelegramWebhookURL == "" {
		s.log.Warn("telegram enabled but TELEGRAM_WEBHOOK_URL is empty; bot will not receive updates")
		return nil
	}
	if _, _, err := s.tgClient.GetMe(ctx); err != nil {
		return fmt.Errorf("telegram getMe: %w", err)
	}
	if err := s.tgClient.SetWebhook(ctx, s.cfg.TelegramWebhookURL, s.cfg.TelegramWebhookSecret); err != nil {
		return fmt.Errorf("telegram setWebhook: %w", err)
	}
	s.log.Info("telegram webhook registered", slog.String("url", s.cfg.TelegramWebhookURL))
	return nil
}
