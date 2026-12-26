package middleware

import (
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"testhub/internal/config"
)

func buildAllowedOrigins(cfg *config.Config) map[string]bool {
	allowed := make(map[string]bool)
	if envOrigins := os.Getenv("CORS_ALLOWED_ORIGINS"); envOrigins != "" {
		for _, o := range strings.Split(envOrigins, ",") {
			if trimmed := strings.TrimSpace(o); trimmed != "" {
				allowed[trimmed] = true
			}
		}
	}
	if cfg != nil && cfg.Domain != "" && cfg.Domain != "localhost" {
		allowed["https://"+cfg.Domain] = true
		allowed["http://"+cfg.Domain] = true
	}
	if cfg == nil || cfg.Environment != "production" {
		allowed["http://localhost:5173"] = true
		allowed["http://127.0.0.1:5173"] = true
		allowed["http://localhost:3000"] = true
		allowed["http://127.0.0.1:3000"] = true
	}
	return allowed
}

func CORS(cfg ...*config.Config) gin.HandlerFunc {
	var appCfg *config.Config
	if len(cfg) > 0 {
		appCfg = cfg[0]
	}
	allowedOrigins := buildAllowedOrigins(appCfg)

	return func(c *gin.Context) {
		origin := c.Request.Header.Get("Origin")
		if origin != "" && allowedOrigins[origin] {
			c.Writer.Header().Set("Access-Control-Allow-Origin", origin)
			c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
			c.Writer.Header().Set("Vary", "Origin")
		}

		reqHeaders := c.Request.Header.Get("Access-Control-Request-Headers")
		if reqHeaders != "" {
			c.Writer.Header().Set("Access-Control-Allow-Headers", reqHeaders)
		} else {
			c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With, X-Session-Id, X-User-Email, Idempotency-Key, idempotency-key")
		}

		c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, DELETE, PATCH")
		c.Writer.Header().Set("Access-Control-Max-Age", "86400")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	}
}
