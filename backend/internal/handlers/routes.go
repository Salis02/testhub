package handlers

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"

	"testhub/internal/cache"
	"testhub/internal/config"
	"testhub/internal/database"
	"testhub/internal/middleware"
	"testhub/internal/repository"
	"testhub/internal/services"
)

func SetupRouter(db *database.DB, cacheClient *cache.Client, cfg *config.Config) *gin.Engine {
	if cfg.Environment == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()
	if cfg.Environment != "test" {
		_ = router.SetTrustedProxies([]string{"127.0.0.1", "::1"})
	}
	router.Use(gin.Recovery())
	router.Use(middleware.RequestID())
	router.Use(middleware.Logger())
	router.Use(middleware.CORS(cfg))

	// Health check
	router.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"status":      "ok",
			"environment": cfg.Environment,
			"timestamp":   time.Now().Format(time.RFC3339),
		})
	})

	// Initialize Local Storage Provider (Search candidate directories)
	candidateUploadDirs := []string{"uploads", filepath.Join("..", "uploads"), filepath.Join("backend", "uploads")}
	uploadBaseDir := "uploads"
	for _, dir := range candidateUploadDirs {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			uploadBaseDir = dir
			break
		}
	}
	_ = os.MkdirAll(filepath.Join(uploadBaseDir, "questions"), 0755)

	storage, err := services.NewLocalStorageProvider(filepath.Join(uploadBaseDir, "questions"), "/uploads/questions", 2*1024*1024)
	if err != nil {
		log.Printf("[Server] Warning: Failed to init storage provider: %v", err)
	}

	testRepo := repository.NewPostgresTestRepository(db)
	examRepo := repository.NewPostgresExamRepository(db)
	subRepo := repository.NewPostgresSubscriptionRepository(db)
	userRepo := repository.NewPostgresUserRepository(db)
	googleOAuth := services.NewGoogleOAuthService(cfg)

	authHandler := NewAuthHandler(db, cfg, testRepo, userRepo, googleOAuth, cacheClient)
	publicHandler := NewPublicHandler(examRepo, subRepo, testRepo, cacheClient)
	adminHandler := NewAdminHandler(db, testRepo, userRepo, examRepo, cacheClient)
	userHandler := NewUserHandler(examRepo)
	paymentGateway := services.NewPaymentGatewayProvider(cfg)
	paymentHandler := NewPaymentHandler(subRepo, testRepo, paymentGateway)
	adminSubHandler := NewAdminSubscriptionHandler(subRepo, testRepo)
	mediaHandler := NewMediaHandler(storage, testRepo)
	aiService := services.NewAIAgentService(cfg)
	aiHandler := NewAIHandler(aiService, testRepo)

	// Serve Static Media Uploads (Fast & Cacheable)
	router.Static("/uploads", uploadBaseDir)

	api := router.Group("/api")
	{
		// =========================================================================
		// 1. PUBLIC ROLE ENDPOINTS (Unauthenticated examinees & visitors)
		// =========================================================================

		// Public Authentication & Identification
		auth := api.Group("/auth")
		{
			auth.POST("/register", middleware.RateLimit(cacheClient, 20, time.Minute, "register"), authHandler.Register)
			auth.POST("/login", middleware.RateLimit(cacheClient, 30, time.Minute, "login"), authHandler.Login)
			auth.POST("/google", middleware.RateLimit(cacheClient, 30, time.Minute, "google_login"), authHandler.GoogleLogin)
			auth.POST("/refresh", middleware.RateLimit(cacheClient, 30, time.Minute, "refresh_token"), authHandler.RefreshToken)
			auth.POST("/logout", authHandler.Logout)
			auth.GET("/me", middleware.AuthRequired(cfg.JWTSecret, cacheClient), authHandler.Me) // Backward-compatible alias
		}

		// Public System Live Stats & Social Proof (FE-HP-01, BE-HP-01)
		public := api.Group("/public")
		{
			public.GET("/stats", publicHandler.GetPublicStats)
			public.GET("/live-stats", publicHandler.GetPublicStats)
		}

		// Public Test Discovery & Leaderboard
		tests := api.Group("/tests")
		{
			tests.GET("", publicHandler.ListTests)
			tests.GET("/:testId", publicHandler.GetTest)
			tests.GET("/:testId/leaderboard", publicHandler.GetLeaderboard)
			tests.POST("/:testId/start", middleware.OptionalAuth(cfg.JWTSecret, cacheClient), middleware.RateLimit(cacheClient, 10, time.Minute, "start_test"), publicHandler.StartTest)
		}

		// Public Test Session Engine (Frictionless Exam Taking)
		sessions := api.Group("/sessions")
		sessions.Use(middleware.OptionalAuth(cfg.JWTSecret, cacheClient))
		{
			sessions.GET("/:sessionId/questions", publicHandler.GetQuestions)
			sessions.GET("/:sessionId/submissions", publicHandler.GetSubmissions)
			sessions.POST("/:sessionId/submit-answer", publicHandler.SubmitAnswer)
			sessions.POST("/:sessionId/finish", middleware.RateLimit(cacheClient, 20, time.Minute, "finish_test"), publicHandler.FinishTest)
		}

		// Public Test Results & Verification Certificates
		results := api.Group("/results")
		{
			results.GET("/:resultId", middleware.OptionalAuth(cfg.JWTSecret, cacheClient), publicHandler.GetResult)
			results.GET("/:resultId/certificate", publicHandler.GetCertificate)
		}

		verify := api.Group("/verify")
		{
			verify.GET("/certificate/:certificateId", publicHandler.VerifyCertificate)
		}

		// Public Payment Gateway (Invoicing, Polling, & Webhooks)
		payments := api.Group("/payments")
		{
			payments.POST("/create-invoice", middleware.OptionalAuth(cfg.JWTSecret, cacheClient), middleware.RateLimit(cacheClient, 15, time.Minute, "create_invoice"), paymentHandler.CreateInvoice)
			payments.GET("/status/:orderId", middleware.RateLimit(cacheClient, 60, time.Minute, "order_status"), paymentHandler.GetOrderStatus)
			payments.POST("/webhook", paymentHandler.HandleWebhook)
		}

		// AI Assistance & Copilot (Protected for authenticated users / creators / admins)
		ai := api.Group("/ai")
		ai.Use(middleware.AuthRequired(cfg.JWTSecret, cacheClient))
		ai.Use(middleware.RateLimit(cacheClient, 20, time.Minute, "ai_requests"))
		{
			ai.POST("/generate-questions", aiHandler.GenerateQuestions)
			ai.POST("/stream-generate-questions", aiHandler.StreamGenerateQuestions)
			ai.POST("/grade-essay", aiHandler.GradeEssay)
		}

		// =========================================================================
		// 2. USER ROLE ENDPOINTS (Authenticated Examinees / Students)
		// =========================================================================
		user := api.Group("/user")
		user.Use(middleware.AuthRequired(cfg.JWTSecret, cacheClient))
		{
			user.GET("/me", authHandler.Me)
			user.GET("/subscriptions", paymentHandler.GetUserSubscriptions)
			user.GET("/history", userHandler.GetExamHistory)
			user.GET("/stats", userHandler.GetExamStats)
		}

		// =========================================================================
		// 3. ADMIN & CREATOR ROLE ENDPOINTS (Admin & Platform Managers)
		// =========================================================================
		admin := api.Group("/admin")
		admin.Use(middleware.AuthRequired(cfg.JWTSecret, cacheClient))
		admin.Use(middleware.RequireCreatorOrAdmin())
		{
			// Dashboard & Analytics
			admin.GET("/stats", adminHandler.GetStats)
			admin.GET("/audit-logs", adminHandler.GetAuditLogs)
			admin.GET("/tests/:testId/analytics", adminHandler.GetAnalytics)

			// Test & Question Bank Management
			admin.GET("/tests", adminHandler.ListTests)
			admin.POST("/tests", adminHandler.CreateTest)
			admin.GET("/tests/:testId", adminHandler.GetTest)
			admin.PUT("/tests/:testId", adminHandler.UpdateTest)
			admin.POST("/tests/:testId/toggle-publish", adminHandler.TogglePublish)
			admin.DELETE("/tests/:testId", adminHandler.DeleteTest)

			// Essay Manual Grading & AI Auto-Grader
			admin.GET("/essays", adminHandler.GetPendingEssays)
			admin.POST("/essays/:essayId/grade", adminHandler.GradeEssay)
			admin.POST("/essays/ai-grade", aiHandler.GradeEssay)

			// Media Uploads
			admin.POST("/upload-media", mediaHandler.UploadMedia)
			admin.DELETE("/media", mediaHandler.DeleteMedia)

			// Strict Admin Only (Subscription overrides & User access control)
			strictAdmin := admin.Group("")
			strictAdmin.Use(middleware.RequireAdmin())
			{
				// Subscription Management & Manual Overrides
				strictAdmin.GET("/subscriptions", adminSubHandler.ListSubscriptions)
				strictAdmin.POST("/subscriptions/manual-grant", adminSubHandler.ManualGrant)
				strictAdmin.PUT("/subscriptions/:id/status", adminSubHandler.UpdateStatus)
				strictAdmin.DELETE("/subscriptions/:id/revoke", adminSubHandler.Revoke)

				// User Management & Access Control
				strictAdmin.GET("/users", adminHandler.ListUsers)
				strictAdmin.PATCH("/users/:userId/status", adminHandler.ToggleUserStatus)
				strictAdmin.PUT("/users/:userId/role", adminHandler.UpdateUserRole)
			}
		}
	}

	return router
}
