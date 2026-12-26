package tests

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"testhub/internal/models"
)

func TestHealthCheck(t *testing.T) {
	_, _, router := setupTestApp(t)

	req, _ := http.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
}

func findRefreshCookie(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == "testhub_refresh_token" {
			return c
		}
	}
	return nil
}

func TestAuthFlow(t *testing.T) {
	_, _, router := setupTestApp(t)

	uniqueIP := fmt.Sprintf("10.1.%d.%d", (time.Now().UnixNano()/1000)%250+1, time.Now().UnixNano()%250+1)
	uniqueEmail := "test-" + time.Now().Format("20060102150405.000") + "@example.com"
	regBody, _ := json.Marshal(models.RegisterRequest{
		Email:    uniqueEmail,
		Password: "SecurePassword123!",
		FullName: "Test User",
		Role:     "creator",
	})

	req, _ := http.NewRequest("POST", "/api/auth/register", bytes.NewBuffer(regBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", uniqueIP)
	req.RemoteAddr = uniqueIP + ":12345"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("Register failed with status %d: %s", w.Code, w.Body.String())
	}

	var authResp models.AuthResponse
	_ = json.Unmarshal(w.Body.Bytes(), &authResp)
	if authResp.Token == "" {
		t.Errorf("Expected token to be returned")
	}

	// Test Login
	loginBody, _ := json.Marshal(models.LoginRequest{
		Email:    uniqueEmail,
		Password: "SecurePassword123!",
	})
	reqLogin, _ := http.NewRequest("POST", "/api/auth/login", bytes.NewBuffer(loginBody))
	reqLogin.Header.Set("Content-Type", "application/json")
	reqLogin.Header.Set("X-Forwarded-For", uniqueIP)
	reqLogin.RemoteAddr = uniqueIP + ":12345"
	wLogin := httptest.NewRecorder()
	router.ServeHTTP(wLogin, reqLogin)

	if wLogin.Code != http.StatusOK {
		t.Fatalf("Login failed with status %d: %s", wLogin.Code, wLogin.Body.String())
	}

	var loginResp models.AuthResponse
	_ = json.Unmarshal(wLogin.Body.Bytes(), &loginResp)
	if loginResp.RefreshToken != "" {
		t.Fatalf("Security error: refresh_token must not be returned in JSON body")
	}
	loginCookie := findRefreshCookie(t, wLogin)
	if loginCookie == nil || loginCookie.Value == "" || !loginCookie.HttpOnly {
		t.Fatalf("Expected HttpOnly testhub_refresh_token cookie on login, got %+v", loginCookie)
	}

	// Test Refresh Token via HttpOnly Cookie
	reqRefresh, _ := http.NewRequest("POST", "/api/auth/refresh", nil)
	reqRefresh.AddCookie(loginCookie)
	wRefresh := httptest.NewRecorder()
	router.ServeHTTP(wRefresh, reqRefresh)

	if wRefresh.Code != http.StatusOK {
		t.Fatalf("Refresh token failed with status %d: %s", wRefresh.Code, wRefresh.Body.String())
	}

	var refreshResp models.AuthResponse
	_ = json.Unmarshal(wRefresh.Body.Bytes(), &refreshResp)
	if refreshResp.Token == "" {
		t.Fatalf("Expected new access token after refresh")
	}
	if refreshResp.RefreshToken != "" {
		t.Fatalf("Security error: rotated refresh_token must not be returned in JSON body")
	}
	rotatedCookie := findRefreshCookie(t, wRefresh)
	if rotatedCookie == nil || rotatedCookie.Value == "" || !rotatedCookie.HttpOnly {
		t.Fatalf("Expected rotated HttpOnly testhub_refresh_token cookie, got %+v", rotatedCookie)
	}

	// Test Logout & Invalidation via HttpOnly Cookie
	reqLogout, _ := http.NewRequest("POST", "/api/auth/logout", nil)
	reqLogout.Header.Set("Authorization", "Bearer "+refreshResp.Token)
	reqLogout.AddCookie(rotatedCookie)
	wLogout := httptest.NewRecorder()
	router.ServeHTTP(wLogout, reqLogout)

	if wLogout.Code != http.StatusOK {
		t.Fatalf("Logout failed with status %d: %s", wLogout.Code, wLogout.Body.String())
	}
	clearedCookie := findRefreshCookie(t, wLogout)
	if clearedCookie == nil || clearedCookie.MaxAge >= 0 {
		t.Fatalf("Expected testhub_refresh_token cookie to be cleared on logout, got %+v", clearedCookie)
	}

	// Verify logged-out access token is rejected
	reqMe, _ := http.NewRequest("GET", "/api/user/me", nil)
	reqMe.Header.Set("Authorization", "Bearer "+refreshResp.Token)
	wMe := httptest.NewRecorder()
	router.ServeHTTP(wMe, reqMe)

	if wMe.Code != http.StatusUnauthorized {
		t.Fatalf("Expected HTTP 401 for invalidated access token after logout, got %d", wMe.Code)
	}

	// Verify logged-out refresh cookie is rejected
	reqBadRefresh, _ := http.NewRequest("POST", "/api/auth/refresh", nil)
	reqBadRefresh.AddCookie(rotatedCookie)
	wBadRefresh := httptest.NewRecorder()
	router.ServeHTTP(wBadRefresh, reqBadRefresh)

	if wBadRefresh.Code != http.StatusUnauthorized {
		t.Fatalf("Expected HTTP 401 for invalidated refresh token after logout, got %d", wBadRefresh.Code)
	}
}

func TestGoogleAuthFlow(t *testing.T) {
	_, _, router := setupTestApp(t)

	uniqueIP := fmt.Sprintf("10.2.%d.%d", (time.Now().UnixNano()/1000)%250+1, time.Now().UnixNano()%250+1)
	googleEmail := fmt.Sprintf("google-%d@test.com", time.Now().UnixNano())
	mockToken := fmt.Sprintf("mock-google-token:%s:Google Tester", googleEmail)

	// 1. Test successful Google Login (auto-registration)
	reqBody, _ := json.Marshal(models.GoogleAuthRequest{
		Credential: mockToken,
		Role:       "student",
	})
	req, _ := http.NewRequest("POST", "/api/auth/google", bytes.NewBuffer(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", uniqueIP)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("Google login failed with status %d: %s", w.Code, w.Body.String())
	}

	var authResp models.AuthResponse
	if err := json.Unmarshal(w.Body.Bytes(), &authResp); err != nil {
		t.Fatalf("Failed to parse response: %v", err)
	}

	if authResp.Token == "" || authResp.RefreshToken != "" {
		t.Errorf("Expected access token and empty JSON refresh_token, got %+v", authResp)
	}
	googleCookie := findRefreshCookie(t, w)
	if googleCookie == nil || googleCookie.Value == "" || !googleCookie.HttpOnly {
		t.Errorf("Expected HttpOnly testhub_refresh_token cookie on Google login, got %+v", googleCookie)
	}
	if authResp.Email != googleEmail {
		t.Errorf("Expected email %s, got %s", googleEmail, authResp.Email)
	}
	if authResp.FullName != "Google Tester" {
		t.Errorf("Expected name 'Google Tester', got %s", authResp.FullName)
	}

	// 2. Test subsequent login (user exists)
	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest("POST", "/api/auth/google", bytes.NewBuffer(reqBody))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Forwarded-For", uniqueIP)
	router.ServeHTTP(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("Subsequent Google login failed with status %d: %s", w2.Code, w2.Body.String())
	}

	// 3. Test Invalid Credential
	invalidBody, _ := json.Marshal(models.GoogleAuthRequest{
		Credential: "invalid-token-here",
	})
	w3 := httptest.NewRecorder()
	req3, _ := http.NewRequest("POST", "/api/auth/google", bytes.NewBuffer(invalidBody))
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set("X-Forwarded-For", uniqueIP)
	router.ServeHTTP(w3, req3)

	if w3.Code != http.StatusUnauthorized {
		t.Fatalf("Expected 401 for invalid Google token, got %d: %s", w3.Code, w3.Body.String())
	}
}

