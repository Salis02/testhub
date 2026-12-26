package middleware

import (
	"context"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"testhub/internal/logger"
)

// RequestID extracts X-Request-ID from headers or generates a new one,
// injecting it into Gin context, Go context, and HTTP response headers.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := c.GetHeader("X-Request-ID")
		if reqID == "" {
			reqID = uuid.New().String()
		}

		c.Header("X-Request-ID", reqID)
		c.Set("request_id", reqID)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), logger.RequestIDKey, reqID))

		c.Next()
	}
}

// Logger middleware logs incoming HTTP requests using structured slog with level segregation
func Logger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		raw := c.Request.URL.RawQuery

		c.Next()

		if raw != "" {
			path = path + "?" + raw
		}

		status := c.Writer.Status()
		latency := time.Since(start)
		clientIP := c.ClientIP()
		method := c.Request.Method
		errMsg := c.Errors.ByType(gin.ErrorTypePrivate).String()

		ctx := c.Request.Context()
		attrs := []any{
			"status", status,
			"method", method,
			"path", path,
			"latency_ms", latency.Milliseconds(),
			"client_ip", clientIP,
		}
		if errMsg != "" {
			attrs = append(attrs, "error", errMsg)
		}

		switch {
		case status >= 500:
			slog.ErrorContext(ctx, "HTTP request internal error", attrs...)
		case status >= 400:
			slog.WarnContext(ctx, "HTTP request client error", attrs...)
		default:
			slog.InfoContext(ctx, "HTTP request handled", attrs...)
		}
	}
}
