package tests

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestIDAndStructuredLoggingIntegration(t *testing.T) {
	_, _, router := setupTestApp(t)

	// 1. Automatic Request ID Generation
	reqAuto, _ := http.NewRequest("GET", "/health", nil)
	wAuto := httptest.NewRecorder()
	router.ServeHTTP(wAuto, reqAuto)

	if wAuto.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK from /health, got %d", wAuto.Code)
	}

	reqIDAuto := wAuto.Header().Get("X-Request-ID")
	if reqIDAuto == "" {
		t.Fatalf("Expected X-Request-ID header in response, but got empty string")
	}

	// 2. Preserving Client Provided Request ID
	customReqID := "client-trace-uuid-9999"
	reqCustom, _ := http.NewRequest("GET", "/health", nil)
	reqCustom.Header.Set("X-Request-ID", customReqID)
	wCustom := httptest.NewRecorder()
	router.ServeHTTP(wCustom, reqCustom)

	if wCustom.Code != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", wCustom.Code)
	}

	reqIDCustom := wCustom.Header().Get("X-Request-ID")
	if reqIDCustom != customReqID {
		t.Fatalf("Expected preserved X-Request-ID %q, got %q", customReqID, reqIDCustom)
	}
}
