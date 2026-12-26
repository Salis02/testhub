package logger_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"testhub/internal/logger"
)

func TestLoggerInitializationAndLevels(t *testing.T) {
	// 1. Test Production JSON Handler and Log Level Filtering
	var bufProd bytes.Buffer
	lProd := logger.InitWithWriter("production", "warn", &bufProd)

	ctx := context.WithValue(context.Background(), logger.RequestIDKey, "test-req-12345")

	// Debug and Info should be filtered out because level is "warn"
	lProd.DebugContext(ctx, "debug message should be skipped")
	lProd.InfoContext(ctx, "info message should be skipped")

	if bufProd.Len() > 0 {
		t.Fatalf("Expected debug/info to be filtered out in warn level, got: %s", bufProd.String())
	}

	// Warn and Error should be emitted in JSON format with request_id
	lProd.WarnContext(ctx, "warning alert", "component", "payment")

	var parsed map[string]interface{}
	if err := json.Unmarshal(bufProd.Bytes(), &parsed); err != nil {
		t.Fatalf("Expected JSON log output in production, got error: %v, raw: %s", err, bufProd.String())
	}

	if parsed["msg"] != "warning alert" {
		t.Errorf("Expected msg 'warning alert', got: %v", parsed["msg"])
	}
	if parsed["request_id"] != "test-req-12345" {
		t.Errorf("Expected request_id 'test-req-12345', got: %v", parsed["request_id"])
	}
	if parsed["component"] != "payment" {
		t.Errorf("Expected component 'payment', got: %v", parsed["component"])
	}

	// 2. Test Development Text Handler
	var bufDev bytes.Buffer
	lDev := logger.InitWithWriter("development", "debug", &bufDev)

	lDev.DebugContext(ctx, "debug message in dev", "foo", "bar")
	devOutput := bufDev.String()
	if !strings.Contains(devOutput, "level=DEBUG") || !strings.Contains(devOutput, "request_id=test-req-12345") {
		t.Fatalf("Expected text format with debug level and request_id, got: %s", devOutput)
	}
}
