package dashboard

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vietelite_mcp_go/config"
	"vietelite_mcp_go/db"
)

func TestDashboardAuthAndAPIKeys(t *testing.T) {
	if err := db.InitAPIKeyStoreWithPath(filepath.Join(t.TempDir(), "apikeys.db")); err != nil {
		t.Fatalf("InitAPIKeyStoreWithPath failed: %v", err)
	}

	t.Run("unconfigured credentials block login", func(t *testing.T) {
		h := New(config.DBConfig{}, time.Now(), filepath.Join(t.TempDir(), "mcp.log"))
		mux := http.NewServeMux()
		h.RegisterRoutes(mux)

		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("expected 303 redirect to unconfigured notice, got %d", rec.Code)
		}

		apiReq := httptest.NewRequest(http.MethodGet, "/api/dashboard/overview", nil)
		apiRec := httptest.NewRecorder()
		mux.ServeHTTP(apiRec, apiReq)
		if apiRec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 on protected API, got %d", apiRec.Code)
		}
	})

	t.Run("login, create key, list key, revoke key, logout", func(t *testing.T) {
		cfg := config.DBConfig{
			DashboardUsername: "admin",
			DashboardPassword: "supersecret",
			ServerPort:        8080,
		}
		h := New(cfg, time.Now(), filepath.Join(t.TempDir(), "mcp.log"))
		mux := http.NewServeMux()
		h.RegisterRoutes(mux)

		// Wrong password
		form := url.Values{"username": {"admin"}, "password": {"wrong"}}
		badReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
		badReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		badRec := httptest.NewRecorder()
		mux.ServeHTTP(badRec, badReq)
		if loc := badRec.Header().Get("Location"); loc != "/?error=1" {
			t.Fatalf("expected redirect to /?error=1, got %q", loc)
		}

		// Valid login
		goodForm := url.Values{"username": {"admin"}, "password": {"supersecret"}}
		loginReq := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(goodForm.Encode()))
		loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		loginRec := httptest.NewRecorder()
		mux.ServeHTTP(loginRec, loginReq)
		if loginRec.Code != http.StatusSeeOther || loginRec.Header().Get("Location") != "/" {
			t.Fatalf("expected 303 redirect to /, got %d (%s)", loginRec.Code, loginRec.Header().Get("Location"))
		}

		cookies := loginRec.Result().Cookies()
		if len(cookies) == 0 {
			t.Fatal("expected session cookie to be set")
		}
		sessionCookie := cookies[0]

		// Create API key
		body, _ := json.Marshal(map[string]string{"name": "Test Client"})
		createReq := httptest.NewRequest(http.MethodPost, "/api/dashboard/apikeys", bytes.NewReader(body))
		createReq.AddCookie(sessionCookie)
		createRec := httptest.NewRecorder()
		mux.ServeHTTP(createRec, createReq)
		if createRec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d: %s", createRec.Code, createRec.Body.String())
		}

		var created db.APIKeyCreated
		if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
			t.Fatalf("decode created key failed: %v", err)
		}
		if !db.ValidateAPIKey(created.RawKey) {
			t.Fatal("expected created API key from dashboard to validate")
		}

		// Revoke API key
		revBody, _ := json.Marshal(map[string]int64{"id": created.ID})
		revReq := httptest.NewRequest(http.MethodPost, "/api/dashboard/apikeys/revoke", bytes.NewReader(revBody))
		revReq.AddCookie(sessionCookie)
		revRec := httptest.NewRecorder()
		mux.ServeHTTP(revRec, revReq)
		if revRec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK on revoke, got %d", revRec.Code)
		}
		if db.ValidateAPIKey(created.RawKey) {
			t.Fatal("expected revoked key to fail validation")
		}

		// Logout invalidates session
		outReq := httptest.NewRequest(http.MethodPost, "/logout", nil)
		outReq.AddCookie(sessionCookie)
		outRec := httptest.NewRecorder()
		mux.ServeHTTP(outRec, outReq)

		afterReq := httptest.NewRequest(http.MethodGet, "/api/dashboard/overview", nil)
		afterReq.AddCookie(sessionCookie)
		afterRec := httptest.NewRecorder()
		mux.ServeHTTP(afterRec, afterReq)
		if afterRec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 after logout, got %d", afterRec.Code)
		}

		applyUnauthReq := httptest.NewRequest(http.MethodPost, "/api/dashboard/apply-update", nil)
		applyUnauthRec := httptest.NewRecorder()
		mux.ServeHTTP(applyUnauthRec, applyUnauthReq)
		if applyUnauthRec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401 on unauthenticated apply-update, got %d", applyUnauthRec.Code)
		}
	})
}
