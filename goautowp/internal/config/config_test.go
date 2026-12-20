package config

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestConfigFiles(t *testing.T) {
	t.Parallel()

	local, err := ReadConfig("../..", nil)
	require.NoError(t, err)
	require.NotEmpty(t, local.PostgresDSN)

	compose, err := os.ReadFile("../../../goautowp-config.yaml")
	require.NoError(t, err)

	docker, err := ReadConfig("../..", bytes.NewReader(compose))
	require.NoError(t, err)
	require.NotEmpty(t, docker.Keycloak.ClientSecret)
}

func TestReadConfigOverrides(t *testing.T) {
	t.Parallel()

	config, err := ReadConfig("../..", strings.NewReader(`
languages:
  en:
    hostname: "00123"
recaptcha:
  public-key: "00123"
  private-key: "sample: value # literal"
postgres-pool:
  conn-max-lifetime: 42s
`))
	require.NoError(t, err)
	require.Empty(t, config.Keycloak.ClientSecret)
	require.Equal(t, "00123", config.Languages["en"].Hostname)
	require.NotEmpty(t, config.Languages["en"].Timezone)
	require.Equal(t, "00123", config.Recaptcha.PublicKey)
	require.Equal(t, "sample: value # literal", config.Recaptcha.PrivateKey)
	require.Equal(t, 42*time.Second, config.PostgresPool.ConnMaxLifetime)
}

func TestPoolLimitsAfterMerge(t *testing.T) {
	t.Parallel()

	defaults := []byte("postgres-pool: {max-open-conns: 10, max-idle-conns: 10}")
	_, err := decodeConfig(defaults, []byte("postgres-pool: {max-open-conns: 5}"))
	require.ErrorIs(t, err, errIdleLimit)

	_, err = decodeConfig(defaults, []byte("postgres-pool: {max-open-conns: 0}"))
	require.NoError(t, err)
}

func TestRejectInvalidConfig(t *testing.T) {
	t.Parallel()

	for name, input := range map[string]string{
		"negative idle limit":         "postgres-pool: {max-idle-conns: -1}",
		"negative open limit":         "postgres-pool: {max-open-conns: -1}",
		"negative price":              "donations-vod-price: -1",
		"unknown":                     "log-level: debug",
		"unknown nested key":          "feedback: {captcha: true}",
		"unknown language key":        "languages: {en: {hostame: example.org}}",
		"empty unknown object":        "stale: {}",
		"malformed":                   "recaptcha: {",
		"duplicate":                   "captcha: true\ncaptcha: false",
		"second document":             "captcha: true\n---\ncaptcha: false",
		"invalid duration":            "grpc: {slow-call-threshold: soon}",
		"scalar instead of object":    "smtp: false",
		"number instead of string":    "recaptcha: {public-key: 00123}",
		"string instead of number":    "smtp: {port: \"25\"}",
		"fraction instead of integer": "smtp: {port: 25.5}",
		"null document":               "null",
		"overflow":                    "donations-vod-price: 2147483648",
		"empty":                       "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := decodeConfig([]byte("smtp: {port: 25}"), []byte(input))
			require.Error(t, err)
		})
	}
}
