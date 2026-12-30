package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"vietelite_mcp_go/logger"
)

// AuthMiddleware validates incoming MCP requests against a static Bearer token.
func AuthMiddleware(authToken string) func(http.Handler) http.Handler {
	return AuthMiddlewareWithKeys(authToken, nil, nil)
}

// AuthMiddlewareWithKeys validates requests against either the static authToken
// or a dynamic API key validator (e.g. SQLite-backed keys created in the dashboard).
// If authToken is empty and hasActiveKeys returns false (or is nil), requests pass through.
func AuthMiddlewareWithKeys(
	authToken string,
	validateKey func(string) bool,
	hasActiveKeys func() bool,
) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requireAuth := authToken != "" || (hasActiveKeys != nil && hasActiveKeys())
			if !requireAuth {
				next.ServeHTTP(w, r)
				return
			}

			token := extractToken(r)
			if token == "" {
				logger.Warn("AUTH", "Missing Authorization header from %s", r.RemoteAddr)
				http.Error(w, "Unauthorized: Missing token", http.StatusUnauthorized)
				return
			}

			if authToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(authToken)) == 1 {
				logger.Info("AUTH", "Authenticated request (static token) from %s", r.RemoteAddr)
				next.ServeHTTP(w, r)
				return
			}

			if validateKey != nil && validateKey(token) {
				logger.Info("AUTH", "Authenticated request (api key) from %s", r.RemoteAddr)
				next.ServeHTTP(w, r)
				return
			}

			logger.Warn("AUTH", "Invalid token from %s", r.RemoteAddr)
			http.Error(w, "Unauthorized: Invalid token", http.StatusUnauthorized)
		})
	}
}

func extractToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if len(auth) >= 7 && strings.EqualFold(auth[:7], "Bearer ") {
			return strings.TrimSpace(auth[7:])
		}
		return auth
	}
	return strings.TrimSpace(r.Header.Get("X-API-Key"))
}
