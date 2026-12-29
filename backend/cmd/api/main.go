package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/zood/video-manager/internal/auth"
	"github.com/zood/video-manager/internal/config"
	cosclient "github.com/zood/video-manager/internal/cos"
	"github.com/zood/video-manager/internal/handler"
	"github.com/zood/video-manager/internal/middleware"
	"github.com/zood/video-manager/internal/queue"
	redisclient "github.com/zood/video-manager/internal/redis"
	"github.com/zood/video-manager/internal/repository"
	"github.com/zood/video-manager/internal/service"
)

func main() {
	cfg := config.Load()

	if err := service.EnsureDirs(cfg.UploadDir, cfg.TempDir); err != nil {
		log.Fatalf("ensure dirs: %v", err)
	}

	db, err := repository.NewDB(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}

	cos, err := cosclient.NewClient(cfg)
	if err != nil {
		log.Fatalf("cos client: %v", err)
	}

	redis := redisclient.NewClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := redis.Ping(ctx); err != nil {
		log.Printf("warning: redis ping failed: %v", err)
	}
	cancel()

	q := queue.NewClient(cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB)
	defer q.Close()

	validator := auth.NewValidator(cfg)
	authMiddleware := middleware.NewAuthMiddleware(validator)

	videoRepo := repository.NewVideoRepository(db)
	usageRepo := repository.NewUsageRepository(db)

	videoSvc := service.NewVideoService(cfg, videoRepo, q)
	chunkUploadSvc := service.NewChunkUploadService(cfg, videoSvc)
	playbackSvc := service.NewPlaybackService(cfg, videoRepo, usageRepo, redis, cos)
	authSvc := service.NewAuthService(cfg, validator)

	adminHandler := handler.NewAdminHandler(cfg, videoSvc)
	chunkUploadHandler := handler.NewChunkUploadHandler(chunkUploadSvc)
	videoHandler := handler.NewVideoHandler(videoSvc, playbackSvc)
	authHandler := handler.NewAuthHandler(authSvc)

	r := gin.New()
	// Log the route and timing without credentials from HLS query strings.
	r.Use(gin.LoggerWithFormatter(func(p gin.LogFormatterParams) string {
		return fmt.Sprintf("[GIN] %s | %d | %v | %s | %s %q\n",
			p.TimeStamp.Format("2006/01/02 - 15:04:05"), p.StatusCode, p.Latency, p.ClientIP, p.Method, p.Request.URL.Path)
	}), gin.Recovery())
	r.Use(middleware.CORS(cfg.CORSOrigins))
	r.GET("/health", handler.Health)
	lifetime, stopSupport := context.WithCancel(context.Background())
	defer stopSupport()
	registerPlatform(lifetime, r, cfg, validator, videoRepo, cos, redis, playbackSvc)

	api := r.Group("/api")
	{
		api.POST("/auth/tencent-token", authHandler.ExchangeTencentToken)

		videos := api.Group("/videos")
		{
			videos.GET("", videoHandler.List)
			videos.GET("/:id", videoHandler.Detail)
			videos.GET("/:id/play", authMiddleware.RequireAuthFromQuery(), videoHandler.Play)
			videos.GET("/:id/preview", videoHandler.Preview)
			videos.GET("/:id/preview/:filepath", videoHandler.PreviewMedia)
			videos.GET("/:id/media/*filepath", authMiddleware.RequireMediaAuth(redis.PlaybackUser), videoHandler.Media)

			authGroup := videos.Group("", authMiddleware.RequireAuth())
			authGroup.POST("/:id/segments", videoHandler.ReportSegment)
		}

		admin := api.Group("/admin")
		{
			admin.POST("/videos/upload", adminHandler.Upload)
			admin.POST("/videos/upload/init", chunkUploadHandler.Init)
			admin.GET("/videos/upload/:uploadId", chunkUploadHandler.Status)
			admin.PUT("/videos/upload/:uploadId/chunks/:index", chunkUploadHandler.UploadChunk)
			admin.POST("/videos/upload/:uploadId/complete", chunkUploadHandler.Complete)
			admin.GET("/videos/:id/watch-stats", videoHandler.WatchStats)
		}
	}

	srv := &http.Server{
		Addr:    ":" + cfg.ServerPort,
		Handler: r,
	}

	go func() {
		log.Printf("api listening on :%s | cos=%s | api_base=%s",
			cfg.ServerPort, cfg.COSCustomDomain, cfg.APIBaseURL)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Fatalf("shutdown: %v", err)
	}
}
