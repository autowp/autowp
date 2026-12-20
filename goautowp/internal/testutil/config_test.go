package testutil

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadConfig(t *testing.T) {
	t.Parallel()

	cfg := LoadConfig("../..")
	require.NotEmpty(t, cfg.Keycloak.ClientSecret)
}
