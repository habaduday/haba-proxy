package api_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/habaduday/haba-proxy/internal/application/api"
	"github.com/habaduday/haba-proxy/internal/application/api/gen"
	"github.com/habaduday/haba-proxy/internal/domain"
)

func TestSecurityHandler_HandleBearerAuth_WhenTokenMatches_ThenAccepts(t *testing.T) {
	// Given
	handler := api.NewSecurityHandler("secret-token")
	ctx := context.Background()

	// When
	gotCtx, err := handler.HandleBearerAuth(ctx, gen.GetJobOperation, gen.BearerAuth{Token: "secret-token"})

	// Then
	require.NoError(t, err)
	assert.Equal(t, ctx, gotCtx)
}

func TestSecurityHandler_HandleBearerAuth_WhenTokenMismatches_ThenReturnsUnauthorized(t *testing.T) {
	// Given
	handler := api.NewSecurityHandler("secret-token")

	// When
	_, err := handler.HandleBearerAuth(context.Background(), gen.GetJobOperation, gen.BearerAuth{Token: "wrong"})

	// Then
	require.ErrorIs(t, err, domain.ErrUnauthorized)
}

func TestSecurityHandler_HandleBearerAuth_WhenTokenEmpty_ThenReturnsUnauthorized(t *testing.T) {
	// Given
	handler := api.NewSecurityHandler("secret-token")

	// When
	_, err := handler.HandleBearerAuth(context.Background(), gen.GetJobOperation, gen.BearerAuth{Token: ""})

	// Then
	require.ErrorIs(t, err, domain.ErrUnauthorized)
}

func TestSecurityHandler_HandleBearerAuth_WhenConfiguredTokenEmpty_ThenRejectsEverything(t *testing.T) {
	// Given
	handler := api.NewSecurityHandler("")

	// When
	_, err := handler.HandleBearerAuth(context.Background(), gen.GetJobOperation, gen.BearerAuth{Token: ""})

	// Then
	require.ErrorIs(t, err, domain.ErrUnauthorized)
}
