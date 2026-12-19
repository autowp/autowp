package picturevalidation

import (
	"testing"

	"github.com/autowp/goautowp/internal/validation"
	"github.com/stretchr/testify/require"
)

func TestValidateSourceURL(t *testing.T) {
	t.Parallel()

	for _, link := range []string{"", "http://example.org", "HTTPS://example.org/a?q=1#section", "https://[::1]:8080/"} {
		trimmed, problems, err := ValidateSourceURL(" " + link + " ")
		require.NoError(t, err)
		require.Empty(t, problems, link)
		require.Equal(t, link, trimmed)
	}

	for _, link := range []string{
		"/path", "//example.org", "*", "mailto:a@example.org", "ftp://example.org",
		"https:opaque", "https://:80", "https://", "https://bad host",
	} {
		_, problems, err := ValidateSourceURL(link)
		require.NoError(t, err)
		require.Equal(t, []string{validation.URLInvalidFormat}, problems, link)
	}
}
