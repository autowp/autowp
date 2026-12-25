package objection

import (
	"strings"
	"testing"

	"github.com/autowp/goautowp/api/pb"
	"github.com/stretchr/testify/require"
)

func TestObjectionOptions(t *testing.T) {
	t.Parallel()

	email := strings.Repeat("a", 64) + "@" + strings.Repeat("b.", 93) + "org"
	opts, violations, err := Options(
		&pb.SuppressAuthorRequest{Reference: " case ", ContactEmail: " " + email + " ", Note: " note "},
		7,
	)
	require.NoError(t, err)
	require.Empty(t, violations)
	require.Equal(t, email, opts.ContactEmail)
	require.Equal(t, "case", opts.Reference)
	require.Equal(t, "note", opts.Note)
	require.EqualValues(t, 7, opts.AuthorUserID)

	_, violations, err = Options(&pb.CreateGdprObjectionRequest{Reference: "case", ContactEmail: email + "a"}, 7)
	require.NoError(t, err)
	require.Len(t, violations, 1)
	require.Equal(t, "contact_email", violations[0].GetField())
}
