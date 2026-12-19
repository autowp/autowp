package validation

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRecaptcha(t *testing.T) {
	t.Parallel()

	validator := &Recaptcha{ClientIP: "127.0.0.1"}
	validator.confirm = func(ip, token string) (bool, error) {
		require.Equal(t, validator.ClientIP, ip)
		require.Equal(t, "token", token)

		return false, nil
	}
	problems, err := validator.IsValidString("")
	require.NoError(t, err)
	require.Equal(t, []string{NotEmptyIsEmpty}, problems)
	problems, err = validator.IsValidString("token")
	require.NoError(t, err)
	require.Equal(t, []string{recaptchaInvalid}, problems)

	validator.confirm = func(string, string) (bool, error) { return true, nil }
	problems, err = validator.IsValidString("token")
	require.NoError(t, err)
	require.Empty(t, problems)

	validator.confirm = func(string, string) (bool, error) { return false, io.ErrUnexpectedEOF }
	_, err = validator.IsValidString("token")
	require.ErrorIs(t, err, errRecaptchaUnavailable)
	require.NotContains(t, err.Error(), io.ErrUnexpectedEOF.Error())
}
