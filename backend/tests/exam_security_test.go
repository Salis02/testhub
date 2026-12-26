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

func registerTestUser(t *testing.T, router http.Handler, prefix string) models.AuthResponse {
	t.Helper()
	ip := fmt.Sprintf("10.4.%d.%d", (time.Now().UnixNano()/1000)%250+1, time.Now().UnixNano()%250+1)
	regBody, _ := json.Marshal(models.RegisterRequest{
		Email:    fmt.Sprintf("%s-%d@example.com", prefix, time.Now().UnixNano()),
		Password: "SecurePassword123!",
		FullName: "Test Examinee " + prefix,
		Role:     "user",
	})
	req, _ := http.NewRequest("POST", "/api/auth/register", bytes.NewBuffer(regBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", ip)
	req.RemoteAddr = ip + ":12345"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("Failed to register %s: %d: %s", prefix, w.Code, w.Body.String())
	}
	var auth models.AuthResponse
	_ = json.Unmarshal(w.Body.Bytes(), &auth)
	return auth
}

func TestPaidSessionOwnershipAndResultIDOR(t *testing.T) {
	_, _, router := setupTestApp(t)
	adminToken := getAdminToken(t, router)

	// 1. Admin creates a paid test
	trueVal := true
	falseVal := false
	createBody, _ := json.Marshal(models.SaveTestDTO{
		Title:                  "Paid Security Test Module",
		Description:            "Testing session IDOR protection",
		Category:               "cpns",
		DurationMinutes:        30,
		PassingScorePercentage: 70,
		PriceIDR:               25000,
		Published:              true,
		Questions: []models.QuestionDTO{
			{
				QuestionNumber:  1,
				QuestionType:    "multiple_choice",
				QuestionText:    "Pertanyaan ujian berbayar?",
				DifficultyLevel: "medium",
				Points:          10,
				Options: []models.OptionDTO{
					{OptionLetter: "A", OptionText: "Opsi Benar", IsCorrect: &trueVal},
					{OptionLetter: "B", OptionText: "Opsi Salah", IsCorrect: &falseVal},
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
		t.Fatalf("Create paid test failed: %d: %s", wCreate.Code, wCreate.Body.String())
	}
	var createdTest models.Test
	_ = json.Unmarshal(wCreate.Body.Bytes(), &createdTest)

	// 2. Register User A & User B, grant access to User A
	userA := registerTestUser(t, router, "ownera")
	userB := registerTestUser(t, router, "otherb")

	grantBody, _ := json.Marshal(models.ManualGrantSubscriptionDTO{
		UserIdentifier: userA.Email,
		TestID:         &createdTest.ID,
		PlanType:       "per_test",
		ValidDays:      30,
		ReasonNotes:    "Security test grant",
	})
	reqGrant, _ := http.NewRequest("POST", "/api/admin/subscriptions/manual-grant", bytes.NewBuffer(grantBody))
	reqGrant.Header.Set("Content-Type", "application/json")
	reqGrant.Header.Set("Authorization", "Bearer "+adminToken)
	wGrant := httptest.NewRecorder()
	router.ServeHTTP(wGrant, reqGrant)
	if wGrant.Code != http.StatusCreated {
		t.Fatalf("Manual grant failed: %d", wGrant.Code)
	}

	// 3. User A starts the test
	reqStart, _ := http.NewRequest("POST", "/api/tests/"+createdTest.ID+"/start", nil)
	reqStart.Header.Set("Authorization", "Bearer "+userA.Token)
	ipStart := fmt.Sprintf("10.6.%d.%d", (time.Now().UnixNano()/1000)%250+1, time.Now().UnixNano()%250+1)
	reqStart.Header.Set("X-Forwarded-For", ipStart)
	reqStart.RemoteAddr = ipStart + ":12345"
	wStart := httptest.NewRecorder()
	router.ServeHTTP(wStart, reqStart)
	if wStart.Code != http.StatusOK {
		t.Fatalf("User A start test failed: %d: %s", wStart.Code, wStart.Body.String())
	}
	var sessResp models.TestSessionResponse
	_ = json.Unmarshal(wStart.Body.Bytes(), &sessResp)
	sessionID := sessResp.SessionID

	// 4. Unauthenticated caller must get 401 on GetQuestions
	reqAnonQ, _ := http.NewRequest("GET", "/api/sessions/"+sessionID+"/questions", nil)
	wAnonQ := httptest.NewRecorder()
	router.ServeHTTP(wAnonQ, reqAnonQ)
	if wAnonQ.Code != http.StatusUnauthorized {
		t.Errorf("Expected 401 for anonymous GetQuestions on owned session, got %d", wAnonQ.Code)
	}

	// 5. User B must get 403 on GetQuestions, SubmitAnswer, and FinishTest
	reqBQ, _ := http.NewRequest("GET", "/api/sessions/"+sessionID+"/questions", nil)
	reqBQ.Header.Set("Authorization", "Bearer "+userB.Token)
	wBQ := httptest.NewRecorder()
	router.ServeHTTP(wBQ, reqBQ)
	if wBQ.Code != http.StatusForbidden {
		t.Errorf("Expected 403 for User B GetQuestions, got %d", wBQ.Code)
	}

	subBody, _ := json.Marshal(map[string]interface{}{"question_id": "any-q"})
	reqBSub, _ := http.NewRequest("POST", "/api/sessions/"+sessionID+"/submit-answer", bytes.NewBuffer(subBody))
	reqBSub.Header.Set("Content-Type", "application/json")
	reqBSub.Header.Set("Authorization", "Bearer "+userB.Token)
	wBSub := httptest.NewRecorder()
	router.ServeHTTP(wBSub, reqBSub)
	if wBSub.Code != http.StatusForbidden {
		t.Errorf("Expected 403 for User B SubmitAnswer, got %d", wBSub.Code)
	}

	reqBFin, _ := http.NewRequest("POST", "/api/sessions/"+sessionID+"/finish", bytes.NewBuffer([]byte(`{"time_spent_seconds":10}`)))
	reqBFin.Header.Set("Content-Type", "application/json")
	reqBFin.Header.Set("Authorization", "Bearer "+userB.Token)
	wBFin := httptest.NewRecorder()
	router.ServeHTTP(wBFin, reqBFin)
	if wBFin.Code != http.StatusForbidden {
		t.Errorf("Expected 403 for User B FinishTest, got %d", wBFin.Code)
	}

	// 6. User A submits invalid question_id -> 400 Bad Request
	badSubBody, _ := json.Marshal(map[string]interface{}{"question_id": "non-existent-foreign-q"})
	reqBadSub, _ := http.NewRequest("POST", "/api/sessions/"+sessionID+"/submit-answer", bytes.NewBuffer(badSubBody))
	reqBadSub.Header.Set("Content-Type", "application/json")
	reqBadSub.Header.Set("Authorization", "Bearer "+userA.Token)
	wBadSub := httptest.NewRecorder()
	router.ServeHTTP(wBadSub, reqBadSub)
	if wBadSub.Code != http.StatusBadRequest {
		t.Errorf("Expected 400 for foreign/invalid question_id, got %d: %s", wBadSub.Code, wBadSub.Body.String())
	}

	// 7. User A finishes the test -> gets resultID
	reqAFin, _ := http.NewRequest("POST", "/api/sessions/"+sessionID+"/finish", bytes.NewBuffer([]byte(`{"time_spent_seconds":30}`)))
	reqAFin.Header.Set("Content-Type", "application/json")
	reqAFin.Header.Set("Authorization", "Bearer "+userA.Token)
	wAFin := httptest.NewRecorder()
	router.ServeHTTP(wAFin, reqAFin)
	if wAFin.Code != http.StatusOK {
		t.Fatalf("User A FinishTest failed: %d: %s", wAFin.Code, wAFin.Body.String())
	}
	var result models.TestResult
	_ = json.Unmarshal(wAFin.Body.Bytes(), &result)

	// 8. User A must NOT be able to fetch questions on finished session
	reqAQAfter, _ := http.NewRequest("GET", "/api/sessions/"+sessionID+"/questions", nil)
	reqAQAfter.Header.Set("Authorization", "Bearer "+userA.Token)
	wAQAfter := httptest.NewRecorder()
	router.ServeHTTP(wAQAfter, reqAQAfter)
	if wAQAfter.Code != http.StatusNotFound {
		t.Errorf("Expected 404 for GetQuestions on finished session, got %d", wAQAfter.Code)
	}

	// 9. User B must get 403 on User A's GetResult (answer key protection)
	reqBRes, _ := http.NewRequest("GET", "/api/results/"+result.ID, nil)
	reqBRes.Header.Set("Authorization", "Bearer "+userB.Token)
	wBRes := httptest.NewRecorder()
	router.ServeHTTP(wBRes, reqBRes)
	if wBRes.Code != http.StatusForbidden {
		t.Errorf("Expected 403 for User B GetResult, got %d", wBRes.Code)
	}
}
