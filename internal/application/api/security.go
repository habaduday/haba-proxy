package api

import (
	"context"
	"crypto/subtle"

	"github.com/habaduday/haba-proxy/internal/application/api/gen"
	"github.com/habaduday/haba-proxy/internal/domain"
)

var _ gen.SecurityHandler = (*SecurityHandler)(nil)

// SecurityHandler validates the bearer token presented by API clients.
type SecurityHandler struct {
	token []byte
}

// NewSecurityHandler creates a security handler that accepts only the given
// API token.
func NewSecurityHandler(token string) *SecurityHandler {
	return &SecurityHandler{token: []byte(token)}
}

// HandleBearerAuth compares the presented token with the configured one in
// constant time.
func (s *SecurityHandler) HandleBearerAuth(
	ctx context.Context,
	_ gen.OperationName,
	t gen.BearerAuth,
) (context.Context, error) {
	if len(s.token) == 0 {
		return nil, domain.ErrUnauthorized
	}

	presented := []byte(t.Token)
	if subtle.ConstantTimeCompare(presented, s.token) != 1 {
		return nil, domain.ErrUnauthorized
	}

	return ctx, nil
}

// ValidateToken checks a presented bearer token with the same constant-time
// comparison used by the generated security handler.
func (s *SecurityHandler) ValidateToken(ctx context.Context, token string) error {
	_, err := s.HandleBearerAuth(ctx, "", gen.BearerAuth{Token: token})
	return err
}
