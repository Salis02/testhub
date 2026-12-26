package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"testhub/internal/config"
	"testhub/internal/models"
	"testhub/internal/services"
)

func TestGoogleMockTokenBlockedOutsideTestEnv(t *testing.T) {
	for _, env := range []string{"production", "development"} {
		cfg := config.LoadConfig()
		cfg.Environment = env
		svc := services.NewGoogleOAuthService(cfg)

		_, err := svc.VerifyIDToken(context.Background(), "mock-google-token:admin@testhub.id:Attacker")
		if err == nil {
			t.Fatalf("Expected mock-google-token to be rejected in %s environment", env)
		}
	}
}

func TestCreatorCrossTenantIsolation(t *testing.T) {
	_, _, router := setupTestApp(t)
	adminToken := getAdminToken(t, router)

	// 1. Admin creates a private paid test
	isTrue := true
	isFalse := false
	createBody, _ := json.Marshal(map[string]interface{}{
		"title":                    "Admin Secret Paid Exam",
		"description":              "Confidential question bank",
		"category":                 "cpns",
		"duration_minutes":         60,
		"passing_score_percentage": 70,
		"price_idr":                50000,
		"published":                false,
		"questions": []models.TestQuestion{
			{
				QuestionText:    "Pertanyaan rahasia admin?",
				QuestionType:    "multiple_choice",
				DifficultyLevel: "hard",
				Points:          10,
				Options: []models.QuestionOption{
					{OptionLetter: "A", OptionText: "Benar", IsCorrect: &isTrue},
					{OptionLetter: "B", OptionText: "Salah", IsCorrect: &isFalse},
				},
			},
		},
	})
	reqCreate, _ := http.NewRequest("POST", "/api/admin/tests", bytes.NewBuffer(createBody))
	reqCreate.Header.Set("Content-Type", "application/json")
	reqCreate.Header.Set("Authorization", "Bearer "+adminToken)
	wCreate := httptest.NewRecorder()
	router.ServeHTTP(wCreate, reqCreate)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("Admin create test failed: %d: %s", wCreate.Code, wCreate.Body.String())
	}

	var createdTest models.Test
	_ = json.Unmarshal(wCreate.Body.Bytes(), &createdTest)

	// 2. Register an independent creator
	ip := fmt.Sprintf("10.2.%d.%d", (time.Now().UnixNano()/1000)%250+1, time.Now().UnixNano()%250+1)
	regBody, _ := json.Marshal(models.RegisterRequest{
		Email:    fmt.Sprintf("creator-%d@example.com", time.Now().UnixNano()),
		Password: "SecurePassword123!",
		FullName: "Other Creator",
		Role:     "creator",
	})
	reqReg, _ := http.NewRequest("POST", "/api/auth/register", bytes.NewBuffer(regBody))
	reqReg.Header.Set("Content-Type", "application/json")
	reqReg.Header.Set("X-Forwarded-For", ip)
	reqReg.RemoteAddr = ip + ":12345"
	wReg := httptest.NewRecorder()
	router.ServeHTTP(wReg, reqReg)
	if wReg.Code != http.StatusCreated {
		t.Fatalf("Creator register failed: %d", wReg.Code)
	}
	var creatorAuth models.AuthResponse
	_ = json.Unmarshal(wReg.Body.Bytes(), &creatorAuth)

	// 3. Creator must NOT be able to GET admin's test (answer key leak)
	reqGet, _ := http.NewRequest("GET", "/api/admin/tests/"+createdTest.ID, nil)
	reqGet.Header.Set("Authorization", "Bearer "+creatorAuth.Token)
	wGet := httptest.NewRecorder()
	router.ServeHTTP(wGet, reqGet)
	if wGet.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for cross-tenant GetTest, got %d", wGet.Code)
	}

	// 4. Creator must NOT be able to GET admin's test analytics
	reqAnalytics, _ := http.NewRequest("GET", "/api/admin/tests/"+createdTest.ID+"/analytics", nil)
	reqAnalytics.Header.Set("Authorization", "Bearer "+creatorAuth.Token)
	wAnalytics := httptest.NewRecorder()
	router.ServeHTTP(wAnalytics, reqAnalytics)
	if wAnalytics.Code != http.StatusForbidden {
		t.Errorf("Expected 403 Forbidden for cross-tenant GetAnalytics, got %d", wAnalytics.Code)
	}

	// 5. Creator's ListTests must NOT contain admin's test
	reqList, _ := http.NewRequest("GET", "/api/admin/tests", nil)
	reqList.Header.Set("Authorization", "Bearer "+creatorAuth.Token)
	wList := httptest.NewRecorder()
	router.ServeHTTP(wList, reqList)
	if wList.Code != http.StatusOK {
		t.Fatalf("Creator ListTests failed: %d", wList.Code)
	}
	var listed []models.Test
	_ = json.Unmarshal(wList.Body.Bytes(), &listed)
	for _, item := range listed {
		if item.ID == createdTest.ID {
			t.Errorf("Cross-tenant leak: creator ListTests returned admin's test %s", createdTest.ID)
		}
	}
}

func TestDeactivatedUserTokenRevokedImmediately(t *testing.T) {
	_, _, router := setupTestApp(t)
	adminToken := getAdminToken(t, router)

	// 1. Register user
	ip := fmt.Sprintf("10.3.%d.%d", (time.Now().UnixNano()/1000)%250+1, time.Now().UnixNano()%250+1)
	regBody, _ := json.Marshal(models.RegisterRequest{
		Email:    fmt.Sprintf("user-%d@example.com", time.Now().UnixNano()),
		Password: "SecurePassword123!",
		FullName: "Regular User",
		Role:     "user",
	})
	reqReg, _ := http.NewRequest("POST", "/api/auth/register", bytes.NewBuffer(regBody))
	reqReg.Header.Set("Content-Type", "application/json")
	reqReg.Header.Set("X-Forwarded-For", ip)
	reqReg.RemoteAddr = ip + ":12345"
	wReg := httptest.NewRecorder()
	router.ServeHTTP(wReg, reqReg)
	var userAuth models.AuthResponse
	_ = json.Unmarshal(wReg.Body.Bytes(), &userAuth)

	// 2. Admin deactivates user
	statusBody, _ := json.Marshal(map[string]bool{"is_active": false})
	reqDeact, _ := http.NewRequest("PATCH", "/api/admin/users/"+userAuth.UserID+"/status", bytes.NewBuffer(statusBody))
	reqDeact.Header.Set("Content-Type", "application/json")
	reqDeact.Header.Set("Authorization", "Bearer "+adminToken)
	wDeact := httptest.NewRecorder()
	router.ServeHTTP(wDeact, reqDeact)
	if wDeact.Code != http.StatusOK {
		t.Fatalf("Failed to deactivate user: %d: %s", wDeact.Code, wDeact.Body.String())
	}

	// 3. Previously issued token must be immediately rejected
	reqMe, _ := http.NewRequest("GET", "/api/user/me", nil)
	reqMe.Header.Set("Authorization", "Bearer "+userAuth.Token)
	wMe := httptest.NewRecorder()
	router.ServeHTTP(wMe, reqMe)
	if wMe.Code != http.StatusUnauthorized {
		t.Errorf("Expected 401 Unauthorized for deactivated user's token, got %d", wMe.Code)
	}
}

func TestCORSRejectsUntrustedOrigin(t *testing.T) {
	_, _, router := setupTestApp(t)

	req, _ := http.NewRequest("GET", "/health", nil)
	req.Header.Set("Origin", "https://evil.attacker.example")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if allowOrigin := w.Header().Get("Access-Control-Allow-Origin"); allowOrigin != "" {
		t.Errorf("Expected empty Access-Control-Allow-Origin for untrusted origin, got %q", allowOrigin)
	}
	if allowCreds := w.Header().Get("Access-Control-Allow-Credentials"); allowCreds != "" {
		t.Errorf("Expected empty Access-Control-Allow-Credentials for untrusted origin, got %q", allowCreds)
	}
}
