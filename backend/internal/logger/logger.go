package logger

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

type contextKey string

// RequestIDKey is the context key for tracing HTTP requests
const RequestIDKey contextKey = "request_id"

// Init initializes the global slog default logger based on environment and log level
func Init(env, levelStr string) *slog.Logger {
	return InitWithWriter(env, levelStr, os.Stdout)
}

// InitWithWriter allows directing log output to any io.Writer (useful for tests and custom sinks)
func InitWithWriter(env, levelStr string, w io.Writer) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(strings.TrimSpace(levelStr)) {
	case "debug":
		level = slog.LevelDebug
	case "info":
		level = slog.LevelInfo
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		switch strings.ToLower(strings.TrimSpace(env)) {
		case "production":
			level = slog.LevelInfo
		case "test":
			level = slog.LevelWarn
		default:
			level = slog.LevelDebug
		}
	}

	opts := &slog.HandlerOptions{
		Level: level,
	}

	var baseHandler slog.Handler
	if strings.ToLower(strings.TrimSpace(env)) == "production" {
		baseHandler = slog.NewJSONHandler(w, opts)
	} else {
		baseHandler = slog.NewTextHandler(w, opts)
	}

	wrapped := &requestIDHandler{Handler: baseHandler}
	l := slog.New(wrapped)
	slog.SetDefault(l)
	return l
}

// requestIDHandler automatically extracts request_id from context and attaches it to the log record
type requestIDHandler struct {
	slog.Handler
}

func (h *requestIDHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx != nil {
		if reqID, ok := ctx.Value(RequestIDKey).(string); ok && reqID != "" {
			r.AddAttrs(slog.String("request_id", reqID))
		}
	}
	return h.Handler.Handle(ctx, r)
}

func (h *requestIDHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &requestIDHandler{Handler: h.Handler.WithAttrs(attrs)}
}

func (h *requestIDHandler) WithGroup(name string) slog.Handler {
	return &requestIDHandler{Handler: h.Handler.WithGroup(name)}
}
