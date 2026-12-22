package api

import (
	"net/http"
	"strings"
)

const docsPath = "/docs"

// ExtractBearerToken parses the Authorization header using the same
// case-insensitive Bearer semantics as the generated security handler.
func ExtractBearerToken(header http.Header) (string, bool) {
	values, ok := header["Authorization"]
	if !ok {
		return "", false
	}

	for _, value := range values {
		scheme, token, ok := strings.Cut(value, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") {
			continue
		}
		return token, true
	}

	return "", false
}

// DocsAuthMiddleware protects /docs and every path beneath it with the
// configured bearer token. All other paths are passed through unchanged.
func DocsAuthMiddleware(security *SecurityHandler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !isDocsPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}

			token, ok := ExtractBearerToken(r.Header)
			if !ok || security.ValidateToken(r.Context(), token) != nil {
				WriteError(w, http.StatusUnauthorized, "unauthorized")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func isDocsPath(path string) bool {
	return path == docsPath || strings.HasPrefix(path, docsPath+"/")
}
