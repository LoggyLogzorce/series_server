package middleware

import (
	"net/http"
)

// AuthMiddleware checks for a valid API token in the Authorization header.
// Format: "Bearer <token>". If the configured token is empty, auth is skipped.
func Auth(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}

		header := r.Header.Get("Authorization")
		expected := "Bearer " + token

		if header != expected {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	})
}
